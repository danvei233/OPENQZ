const base = '/api/v1/portal';
const sessionKey = 'openqz.portal.session.v1';
const modes = new Set(['customer', 'instance']);
const powerActions = new Set(['start', 'stop', 'restart']);
export const systemTypes = [
  { value: 'windows', label: 'Windows' }, { value: 'centos', label: 'CentOS' },
  { value: 'ubuntu', label: 'Ubuntu' }, { value: 'debian', label: 'Debian' },
];

export function loginPayload({ mode, username, password }) {
  if (!modes.has(mode)) throw new Error('请选择登录方式。');
  const input = username?.trim();
  const name = mode === 'customer' ? input?.toLowerCase() : input;
  if (!name || !password) throw new Error('请输入账号和密码。');
  return { mode, username: name, password };
}

export function registrationPayload({ username, displayName, password, passwordConfirmation }) {
  const name = typeof username === 'string' ? username.trim().toLowerCase() : '';
  const display = typeof displayName === 'string' ? displayName.trim() : '';
  if (!/^[a-z\d][a-z\d_.-]{0,62}$/i.test(name)) {
    throw new Error('账号须为 1–63 位字母、数字、点、下划线或连字符，并以字母或数字开头。');
  }
  const encoder = new TextEncoder();
  if (!display || encoder.encode(display).length > 160) throw new Error('请输入 160 字节以内的显示名。');
  const passwordLength = typeof password === 'string' ? encoder.encode(password).length : 0;
  if (passwordLength < 8 || passwordLength > 72) throw new Error('密码须为 8–72 字节。');
  if (password !== passwordConfirmation) throw new Error('两次输入的密码不同，请重新确认。');
  return { username: name, displayName: display, password, passwordConfirmation };
}

export function reinstallPayload({ os, osType, osPassword }) {
  const image = os?.trim();
  if (!image || !/^[a-z\d][a-z\d_.-]{0,159}$/i.test(image)) {
    throw new Error('请输入节点提供的镜像名称，仅使用字母、数字、点、下划线或连字符。');
  }
  if (!systemTypes.some(({ value }) => value === osType)) throw new Error('请选择操作系统类型。');
  const passwordLength = new TextEncoder().encode(osPassword ?? '').length;
  if (passwordLength < 8 || passwordLength > 128 || /[\0\r\n]/.test(osPassword)) {
    throw new Error('请输入 8–128 字节的系统密码，密码中请勿使用换行。');
  }
  return { action: 'reinstall', os: image, osType, osPassword };
}

export function createPortalApi(fetcher = (...args) => fetch(...args)) {
  async function request(path, { method = 'GET', token, body } = {}) {
    let response;
    try {
      response = await fetcher(`${base}${path}`, {
        method,
        headers: {
          Accept: 'application/json',
          ...(body ? { 'Content-Type': 'application/json' } : {}),
          ...(token ? { Authorization: `Bearer ${token}` } : {}),
        },
        ...(body ? { body: JSON.stringify(body) } : {}),
      });
    } catch {
      throw new Error('连接服务失败，请稍后重试。');
    }
    const data = await response.json().catch(() => null);
    if (!response.ok) {
      const messages = { 401: '账号或密码有误。', 403: '当前账号没有操作这台实例的权限。', 404: '当前资源未找到。', 409: '实例当前有操作进行中，请稍后刷新。' };
      const message = path === '/register' ? data?.error : messages[response.status];
      throw Object.assign(new Error(message || data?.error || `请求失败（${response.status}）。`), { status: response.status });
    }
    return data;
  }
  const instancePath = (id) => `/instances/${encodeURIComponent(id)}`;
  return {
    login: (body) => request('/login', { method: 'POST', body }),
    register: (body) => request('/register', { method: 'POST', body }),
    logout: (token) => request('/logout', { method: 'POST', token }),
    list: (token) => request('/instances', { token }),
    get: (token, id) => request(instancePath(id), { token }),
    tasks: (token, id) => request(`${instancePath(id)}/tasks`, { token }),
    action: (token, id, body) => request(`${instancePath(id)}/actions`, { token, method: 'POST', body }),
  };
}

export function createPortalSession(state, api, storage, { dashboardOwnsDetails = false } = {}) {
  let sessionVersion = 0;
  let refreshVersion = 0;
  const latest = new Map();
  Object.assign(state, { session: null, instances: [], selectedId: '', instance: null, tasks: [], listLoading: false, detailLoading: false, submitting: false, signingIn: false, error: '' });

  function useStorage(method, ...args) {
    try { return storage?.[method](sessionKey, ...args); } catch { return null; }
  }

  function signOut(error = '') {
    sessionVersion++;
    refreshVersion++;
    latest.clear();
    useStorage('removeItem');
    Object.assign(state, { session: null, instances: [], selectedId: '', instance: null, tasks: [], listLoading: false, detailLoading: false, submitting: false, signingIn: false, error });
  }

  function handleError(error) {
    if (error.status === 401 && state.session) {
      signOut('登录已失效，请重新登录。');
    } else {
      state.error = error.message;
    }
  }

  async function authenticate(form, registration) {
    if (state.signingIn || state.session) return;
    state.signingIn = true;
    state.error = '';
    const version = sessionVersion;
    try {
      const body = registration ? registrationPayload(form) : loginPayload(form);
      const mode = registration ? 'customer' : body.mode;
      const { username } = body;
      const response = registration ? await api.register(body) : await api.login(body);
      if (!response?.token || typeof response.token !== 'string') throw new Error('登录服务未返回有效会话。');
      if (version !== sessionVersion) return;
      state.session = { token: response.token, mode, username, ...(mode === 'instance' ? { instanceName: username } : {}) };
      useStorage('setItem', JSON.stringify(state.session));
      await loadInstances();
    } catch (error) {
      if (version === sessionVersion) handleError(error);
    } finally {
      if (version === sessionVersion) state.signingIn = false;
    }
  }

  async function restore(preferredId) {
    try {
      const stored = JSON.parse(useStorage('getItem'));
      if (!stored || typeof stored.token !== 'string' || !stored.token || !modes.has(stored.mode)
        || (stored.mode === 'instance' && typeof stored.instanceName !== 'string')) return;
      state.session = stored;
    } catch {
      useStorage('removeItem');
      return;
    }
    await loadInstances(preferredId);
  }

  async function loadInstances(preferredId) {
    if (!state.session || state.listLoading) return;
    const { token, mode, instanceName } = state.session;
    const version = sessionVersion;
    state.listLoading = true;
    state.error = '';
    try {
      const received = await api.list(token) ?? [];
      if (version !== sessionVersion) return;
      state.instances = mode === 'instance' ? received.filter(({ name }) => name === instanceName).slice(0, 1) : received;
      const selected = preferredId || state.selectedId;
      const matched = state.instances.find((entry) => String(entry.id) === String(selected));
      // A customer must choose a machine, including when an old selection is no longer authorized.
      const id = matched?.id ?? (mode === 'instance' || !dashboardOwnsDetails ? state.instances[0]?.id : undefined);
      if (id) {
        await select(id);
      } else {
        clearSelection();
      }
    } catch (error) {
      if (version === sessionVersion) handleError(error);
    } finally {
      if (version === sessionVersion) state.listLoading = false;
    }
  }

  function clearSelection() {
    refreshVersion++;
    Object.assign(state, { selectedId: '', instance: null, tasks: [], detailLoading: false });
  }

  async function select(id) {
    const entry = state.instances.find((item) => item.id === id);
    if (!state.session || !entry) return;
    if (state.selectedId !== id) {
      Object.assign(state, { selectedId: id, instance: null, tasks: [] });
    }
    // MMUI loads its own authorized console details and task history.
    if (dashboardOwnsDetails) {
      refreshVersion++;
      state.instance = entry;
      return;
    }
    await refresh();
  }

  function mergeTasks(id, received) {
    const byId = latest.get(id) || new Map();
    latest.set(id, byId);
    const current = received.filter((task) => task.instanceId === id);
    for (const task of current) byId.delete(task.id);
    return [...current, ...byId.values()].sort((a, b) =>
      (Date.parse(b.createdAt) || 0) - (Date.parse(a.createdAt) || 0)
      || (Date.parse(b.updatedAt) || 0) - (Date.parse(a.updatedAt) || 0));
  }

  async function refresh({ quiet = false } = {}) {
    if (!state.session || !state.selectedId) return;
    const { token } = state.session;
    const id = state.selectedId;
    const version = ++refreshVersion;
    if (!quiet) {
      state.detailLoading = true;
      state.error = '';
    }
    try {
      const [instance, tasks] = await Promise.all([api.get(token, id), api.tasks(token, id)]);
      if (version !== refreshVersion) return;
      if (instance?.id !== id) throw new Error('实例详情与当前选择不匹配，请刷新。');
      state.instance = instance;
      state.instances = state.instances.map((entry) => entry.id === id ? instance : entry);
      state.tasks = mergeTasks(id, tasks ?? []);
    } catch (error) {
      if (version === refreshVersion) {
        if (error.status === 403 || error.status === 404) {
          latest.delete(id);
          state.instances = state.instances.filter((entry) => entry.id !== id);
          Object.assign(state, { selectedId: '', instance: null, tasks: [] });
        }
        handleError(error);
      }
    } finally {
      if (version === refreshVersion) state.detailLoading = false;
    }
  }

  async function perform(action, values, id = state.selectedId) {
    if (!state.session || !id || id !== state.selectedId || state.instance?.id !== id || state.submitting) return;
    const body = action === 'reinstall' ? reinstallPayload(values) : { action };
    if (action !== 'reinstall' && !powerActions.has(action)) throw new Error('请选择有效的实例操作。');
    const version = sessionVersion;
    const { token } = state.session;
    state.submitting = true;
    state.error = '';
    try {
      const task = await api.action(token, id, body);
      if (version !== sessionVersion) return;
      if (!task?.id || task.instanceId !== id) throw new Error('操作服务未返回有效的任务结果。');
      if (!latest.has(id)) latest.set(id, new Map());
      latest.get(id).set(task.id, task);
      if (state.selectedId === id) {
        state.tasks = mergeTasks(id, state.tasks.filter((result) => result.id !== task.id));
        await refresh({ quiet: true });
      }
      return task;
    } catch (error) {
      if (version === sessionVersion) {
        handleError(error);
        if (error.status !== 401) throw error;
      }
    } finally {
      if (version === sessionVersion) state.submitting = false;
    }
  }

  return {
    signIn: (form) => authenticate(form, false),
    register: (form) => authenticate(form, true),
    signOut, restore, loadInstances, select, clearSelection, refresh, perform,
  };
}
