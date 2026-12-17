import test from 'node:test';
import assert from 'node:assert/strict';
import { createPortalApi, createPortalSession, loginPayload, reinstallPayload } from '../src/portal.mjs';

test('legacy single-instance login keeps the VM name casing', () => {
  assert.deepEqual(loginPayload({ mode: 'instance', username: '  上海VM  ', password: 'secret' }),
    { mode: 'instance', username: '上海VM', password: 'secret' });
});

const one = { id: 'one', name: '主机一', nodeId: 'pve', customerId: 'c', state: 'running', os: 'Linux', cpu: 2, memoryMB: 2048, diskGB: 30 };
const two = { ...one, id: 'two', name: '主机二', nodeId: 'hyperv', state: 'stopped' };
const task = { id: 't', instanceId: 'two', action: 'reinstall', state: 'pending', message: '', createdAt: '2026-12-05T01:00:00Z', updatedAt: '2026-12-05T01:00:00Z' };
const key = 'openqz.portal.session.v1';

function fixture(routes = {}, initial = null, options) {
  const entries = new Map(initial ? [[key, JSON.stringify(initial)]] : []);
  const storage = {
    getItem: (name) => entries.get(name) ?? null,
    setItem: (name, value) => entries.set(name, value),
    removeItem: (name) => entries.delete(name),
  };
  const calls = [];
  const api = createPortalApi(async (url, request) => {
    const call = { url, ...request, body: request.body ? JSON.parse(request.body) : undefined };
    calls.push(call);
    const next = routes[`${request.method} ${url}`];
    assert.ok(next, `Unexpected request: ${request.method} ${url}`);
    const result = typeof next === 'function' ? await next(call) : next;
    return Response.json(result.body ?? result, { status: result.status ?? 200 });
  });
  const state = {};
  return { portal: createPortalSession(state, api, storage, options), state, storage, calls };
}

const root = '/api/v1/portal';
const login = `POST ${root}/login`;
const list = `GET ${root}/instances`;
const get = (id) => `GET ${root}/instances/${id}`;
const tasks = (id) => `GET ${root}/instances/${id}/tasks`;

test('MMUI waits for a customer choice even with one machine or a stale selection', async () => {
  const { portal, state, calls } = fixture({
    [login]: { token: 'customer-token' }, [list]: [one],
  }, null, { dashboardOwnsDetails: true });
  await portal.signIn({ mode: 'customer', username: 'customer', password: 'example' });
  assert.equal(state.selectedId, '');
  await portal.select(one.id);
  assert.equal(state.instance.name, one.name);
  portal.clearSelection();
  await portal.loadInstances();
  assert.equal(state.instance, null);
  await portal.restore(two.id);
  assert.equal(state.selectedId, '');
  assert.deepEqual(calls.map(({ url }) => url), [`${root}/login`, ...Array(3).fill(`${root}/instances`)]);
});

test('MMUI opens only the named machine on direct login and restore', async () => {
  const { portal, state } = fixture({
    [login]: { token: 'machine-token' }, [list]: [one, two],
  }, null, { dashboardOwnsDetails: true });
  await portal.signIn({ mode: 'instance', username: two.name, password: 'example' });
  assert.equal(state.selectedId, two.id);
  await portal.restore(one.id);
  assert.equal(state.selectedId, two.id);
  assert.deepEqual(state.instances.map(vm => vm.id), [two.id]);
});

test('MMUI restores only the authorized selection without fetching a second copy of detail or tasks', async () => {
  const { portal, state, calls } = fixture({
    [list]: [{ ...one, id: 1 }, { ...two, id: 2 }],
  }, { token: 'customer-token', mode: 'customer' }, { dashboardOwnsDetails: true });
  await portal.restore('2');
  assert.equal(state.instance.id, 2);
  await portal.select(77);
  assert.equal(state.selectedId, 2);
  await portal.select(1);
  assert.equal(state.instance.id, 1);
  assert.deepEqual(calls.map(({ url }) => url), [`${root}/instances`]);
});

test('uses hostname login credentials, preserves password bytes and restricts direct-instance selection', async () => {
  const { portal, state, storage, calls } = fixture({
    [login]: { token: 'instance-token' },
    [list]: [two, one],
    [get('two')]: two,
    [tasks('two')]: [],
  });
  await portal.signIn({ mode: 'instance', username: '  主机二  ', password: ' pass ' });
  await portal.select('one');
  assert.deepEqual(calls[0].body, { mode: 'instance', username: '主机二', password: ' pass ' });
  assert.equal(calls[1].headers.Authorization, 'Bearer instance-token');
  assert.equal(state.selectedId, 'two');
  assert.deepEqual(state.instances.map(({ id }) => id), ['two']);
  assert.deepEqual(JSON.parse(storage.getItem(key)), { token: 'instance-token', mode: 'instance', username: '主机二', instanceName: '主机二' });
});

test('keeps the newer selection when an earlier instance response arrives late', async () => {
  let sendOne;
  const first = new Promise((resolve) => { sendOne = resolve; });
  const { portal, state } = fixture({
    [list]: [one, two],
    [get('one')]: first,
    [tasks('one')]: [],
    [get('two')]: two,
    [tasks('two')]: [task],
  }, { token: 'customer-token', mode: 'customer' });
  const restoring = portal.restore();
  while (state.selectedId !== 'one') await new Promise(setImmediate);
  await portal.select('two');
  sendOne(one);
  await restoring;
  assert.equal(state.instance.id, 'two');
  assert.equal(state.tasks[0].instanceId, 'two');
});

test('submits validated reinstall fields to the selected instance and keeps its task until history catches up', async () => {
  let history = [];
  const { portal, state, calls } = fixture({
    [list]: [two], [get('two')]: two,
    [tasks('two')]: () => history,
    [`POST ${root}/instances/two/actions`]: task,
  }, { token: 'customer-token', mode: 'customer' });
  await portal.restore();
  await assert.rejects(portal.perform('reinstall', { os: '  ', osType: 'linux', osPassword: 'pass' }));
  assert.equal(calls.filter(({ method }) => method === 'POST').length, 0);
  await portal.perform('reinstall', { os: ' Ubuntu ', osType: 'ubuntu', osPassword: ' pass123 ' });
  assert.deepEqual(calls.find(({ method }) => method === 'POST').body, {
    action: 'reinstall', os: 'Ubuntu', osType: 'ubuntu', osPassword: ' pass123 ',
  });
  assert.equal(state.tasks[0].state, 'pending');
  history = [{ ...task, state: 'failed', message: '镜像不存在' }];
  await portal.refresh();
  assert.equal(state.tasks[0].message, '镜像不存在');
  assert.equal(state.tasks[0].state, 'failed');
});

test('clears the expired session and ignores payloads from its in-flight requests', async () => {
  const { portal, state, storage } = fixture({
    [list]: [one],
    [get('one')]: one,
    [tasks('one')]: { status: 401, body: { error: 'unauthorized' } },
  }, { token: 'expired-token', mode: 'customer' });
  await portal.restore();
  assert.equal(state.session, null);
  assert.deepEqual(state.instances, []);
  assert.equal(state.instance, null);
  assert.equal(storage.getItem(key), null);
  assert.ok(state.error);
});

test('validates login modes and requires a reinstall system type', () => {
  assert.throws(() => loginPayload({ mode: 'admin', username: 'test', password: 'x' }));
  assert.throws(() => loginPayload({ mode: 'customer', username: '  ', password: 'x' }));
  assert.throws(() => reinstallPayload({ os: 'Ubuntu', osType: ' ', osPassword: 'x' }));
});

test('registers a normalized customer account and opens its empty instance list', async () => {
  const { portal, state, storage, calls } = fixture({
    [`POST ${root}/register`]: { status: 201, body: { token: 'registered-token' } },
    [list]: [],
  });
  await portal.register({
    username: '  New.Customer ', displayName: ' 新客户 ',
    password: ' pass123 ', passwordConfirmation: ' pass123 ', mode: 'admin',
  });
  assert.deepEqual(calls[0].body, {
    username: 'new.customer', displayName: '新客户',
    password: ' pass123 ', passwordConfirmation: ' pass123 ',
  });
  assert.equal(calls[1].headers.Authorization, 'Bearer registered-token');
  assert.deepEqual(state.instances, []);
  assert.equal(state.selectedId, '');
  assert.deepEqual(JSON.parse(storage.getItem(key)), {
    token: 'registered-token', mode: 'customer', username: 'new.customer',
  });
});

test('keeps registration failures on the form with a useful duplicate-account error', async () => {
  const { portal, state, storage, calls } = fixture({
    [`POST ${root}/register`]: { status: 409, body: { error: '该账号已存在，请更换账号。' } },
  });
  const valid = { username: 'customer', displayName: '客户', password: 'pass1234', passwordConfirmation: 'pass1234' };
  for (const patch of [
    { username: 'invalid account' }, { displayName: '  ' }, { password: 'short', passwordConfirmation: 'short' },
    { password: '密'.repeat(25), passwordConfirmation: '密'.repeat(25) }, { passwordConfirmation: 'mismatch' },
  ]) {
    await portal.register({ ...valid, ...patch });
    assert.equal(calls.length, 0);
    assert.ok(state.error);
  }
  await portal.register(valid);
  assert.match(state.error, /账号已存在/);
  assert.equal(state.session, null);
  assert.equal(state.signingIn, false);
  assert.equal(storage.getItem(key), null);
  assert.equal(calls.length, 1);
});
