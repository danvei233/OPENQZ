import test from 'node:test';
import assert from 'node:assert/strict';
import {
  formatNetworkRuleField,
  getNetworkRuleState,
  getNetworkRuleLimit,
  getRuleCreationRestriction,
} from '../src/mmui/api/adapters/networkRulePresentation.js';

test('distinguishes a preserved legacy rule from a rule whose application failed', () => {
  const awaitingReview = getNetworkRuleState('unverified');
  assert.deepEqual([awaitingReview.label, awaitingReview.color, awaitingReview.removable], ['旧规则状态未知', 'warning', false]);
  assert.equal(getNetworkRuleState('unknown').label, '节点未返回有效应答');
  assert.deepEqual(
    [getNetworkRuleState('reapply_failed').label, getNetworkRuleState('reapply_failed').removable],
    ['重新应用失败', true],
  );
  assert.equal(getNetworkRuleState('future_rule_state').label, '状态未知');
  assert.equal(getNetworkRuleState('__proto__').label, '状态未知');
});

test('shows a missing rule field separately from a known action or wildcard', () => {
  assert.equal(formatNetworkRuleField('direction', 'out'), '出站');
  assert.equal(formatNetworkRuleField('direction', 'unexpected'), '未知');
  assert.equal(formatNetworkRuleField('method', ''), '未知');
  assert.equal(formatNetworkRuleField('method', 'drop'), '拒绝');
  assert.equal(formatNetworkRuleField('protocol', 'ANY'), '全部协议');
  assert.equal(formatNetworkRuleField('port', '-1'), '全部端口');
  assert.equal(formatNetworkRuleField('ip', '0.0.0.0/0'), '全部 IP');
  assert.equal(formatNetworkRuleField('destinationIP', ''), '—');
  assert.equal(formatNetworkRuleField('destinationIP', '192.0.2.5'), '192.0.2.5');
});

test('explains when new rules need quota information or have no quota left', () => {
  assert.equal(getNetworkRuleLimit({ portLimit: 0 }, 'port'), 0);
  assert.equal(getNetworkRuleLimit({ portLimit: null }, 'port'), null);
  assert.equal(getNetworkRuleLimit({ portLimit: '' }, 'port'), null);
  assert.match(getRuleCreationRestriction({}, 'port', 0), /未返回规则配额/);
  assert.match(getRuleCreationRestriction({ portLimit: 0 }, 'port', 0), /配额为 0/);
  assert.match(getRuleCreationRestriction({ portLimit: 2 }, 'port', 2), /配额已用完/);
  assert.equal(getRuleCreationRestriction({ portLimit: 2 }, 'port', 1), '');
});

test('reports unknown firewall and domain capabilities without inventing a disabled setting', () => {
  assert.match(getRuleCreationRestriction({}, 'firewall', 0), /未返回防火墙状态/);
  assert.match(getRuleCreationRestriction({ firewallEnabled: false }, 'firewall', 0), /待管理员启用/);
  assert.equal(getRuleCreationRestriction({ firewallEnabled: true }, 'firewall', 0), '');
  assert.match(getRuleCreationRestriction({ domainLimit: 2 }, 'domain', 0), /未返回域名转发能力/);
  assert.equal(getRuleCreationRestriction({
    domainSupported: false,
    domainLimit: 2,
    domainUnavailableReason: '当前 KVM 节点缺少域名规则协议',
  }, 'domain', 0), '当前 KVM 节点缺少域名规则协议');
});
