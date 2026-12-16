const states = new Map([
  ['ready', { label: '已生效', color: 'success', removable: true }],
  ['adding', { label: '添加中', color: 'processing' }],
  ['removing', { label: '删除中', color: 'processing' }],
  ['pending', { label: '处理中', color: 'processing' }],
  ['needs_reapply', { label: '迁移后待应用', color: 'warning', removable: true }],
  ['reapplying', { label: '重新应用中', color: 'processing' }],
  ['reapply_failed', { label: '重新应用失败', color: 'error', removable: true }],
  ['inactive', { label: '未生效', color: 'default', removable: true }],
  ['unverified', { label: '旧规则状态未知', color: 'warning', removable: false }],
  ['unknown', { label: '节点未返回有效应答', color: 'warning' }],
  ['failed', { label: '应用失败', color: 'error' }],
]);

export function getNetworkRuleState(state) {
  return states.get(state) ?? { label: '状态未知', color: 'default', removable: false };
}

const labels = {
  direction: new Map([['in', '入站'], ['out', '出站']]),
  method: new Map([['accept', '允许'], ['drop', '拒绝']]),
  protocol: new Map([['ANY', '全部协议'], ['TCP', 'TCP'], ['UDP', 'UDP'], ['ICMP', 'ICMP']]),
};

export function formatNetworkRuleField(key, value) {
  const text = String(value ?? '').trim();
  if (Object.hasOwn(labels, key)) return labels[key].get(text) ?? '未知';
  if (key === 'port' && ['ANY', '-1'].includes(text)) return '全部端口';
  if (key === 'ip' && ['ANY', '0.0.0.0', '0.0.0.0/0'].includes(text)) return '全部 IP';
  if (!text && key === 'name') return '未命名映射';
  return text || '—';
}

export function getNetworkRuleLimit(networkState, kind) {
  if (kind === 'firewall') return null;
  const value = networkState?.[`${kind}Limit`];
  return Number.isInteger(value) && value >= 0 ? value : null;
}

export function getRuleCreationRestriction(networkState, kind, ruleCount) {
  if (kind === 'firewall') {
    if (networkState?.firewallEnabled === true) return '';
    return networkState?.firewallEnabled === false ? '防火墙待管理员启用。' : '服务未返回防火墙状态。';
  }
  if (kind === 'domain' && networkState?.domainSupported !== true) {
    return networkState?.domainSupported === false
      ? networkState.domainUnavailableReason || '域名转发服务待管理员配置。'
      : '服务未返回域名转发能力。';
  }
  const limit = getNetworkRuleLimit(networkState, kind);
  if (limit === null) return '服务未返回规则配额。';
  if (limit === 0) return '规则配额为 0。';
  if (ruleCount >= limit) return '规则配额已用完。';
  return '';
}
