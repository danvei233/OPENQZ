export function buildShareInfoText(host, systemUser, origin) {
  const panelHost = String(host.panelAddress || host.panelDomain || origin).trim();
  const panelUser = String(host.panelUser || host.name || '').trim();

  return [
    'VPS Information',
    '============',
    `核心：${displayShareValue(host.cpu, 0)}核心`,
    `内存：${displayShareValue(host.memory, 0)}GB`,
    `带宽：${displayShareValue(host.bandwidth, 0)}MB`,
    `数据盘：${displayShareValue(host.disk, 0)}GB`,
    `地区：${displayShareValue(host.areaName, '-')}`,
    '============',
    `系统：${displayShareValue(host.osName, '-')}`,
    `地址：${displayShareValue(host.remoteAddress, '-')}`,
    `账号：${systemUser}`,
    `密码：${host.systemPassword || '-'}`,
    '============',
    `面板地址：${panelHost}`,
    `面板账号：${displayShareValue(panelUser, '-')}`,
    `面板密码：${host.panelPassword || '未保存，请先设置面板密码'}`,
    '',
    '===========',
    `${displayShareValue(host.buyDate, '-')}To${displayShareValue(host.expireDate, '-')}`,
  ].join('\n');
}

function displayShareValue(value, fallback) {
  const text = String(value ?? '').trim();
  return text && text !== '-' ? text : fallback;
}
