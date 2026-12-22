import { clsx } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs) {
  return twMerge(clsx(inputs))
}

export function productPrice(value) {
  const price = String(value ?? 0).trim()
  if (!/^\d{1,14}(?:\.\d{1,2})?$/.test(price))
    return '价格无效'
  const [yuan, cents = ''] = price.split('.')
  return `¥${Number(yuan)}.${cents.padEnd(2, '0')}`
}

export const nodeTypeLabels = { kvm: 'KVM', hyperv: 'Hyper-V' }
export const taskActionLabels = { create: '开通', start: '开机', stop: '关机', restart: '重启', reinstall: '系统重装', update: '修改配置', delete: '删除', poweroff: '强制断电', lock: '锁定', unlock: '解锁', recreate: '重建', migrate: '跨节点迁移', reset_network: '重置网络', ip_add: '分配 IP', ip_remove: '移除 IP', ip_primary: '设置主 IP', rule_add: '添加网络规则', rule_remove: '删除网络规则', rule_reapply: '重新下发网络规则' }
Object.assign(taskActionLabels, { 'password': '修改系统密码', 'panel-password': '修改面板密码', 'sync-time': '时间同步', 'iso-mount': '挂载或卸载 ISO', 'boot-order': '修改启动顺序', 'guest-grow-root': '扩展系统分区' })
Object.assign(taskActionLabels, {
  'create_snapshot': '创建快照',
  'restore_snapshot': '恢复快照',
  'remove_snapshot': '删除快照',
  'create_backup': '创建备份',
  'restore_backup': '恢复备份',
  'remove_backup': '删除备份',
  'guest-failover-set': '设置网络灾备',
})
export const taskStateLabels = { pending: '处理中', succeeded: '已完成', failed: '失败', cancelled: '已取消', unknown: '结果未明' }
export const instanceStateLabels = {
  pending: '处理中',
  provisioning: '开通中',
  creating: '开通中',
  running: '运行中',
  stopped: '已关机',
  reinstalling: '重装中',
  recreating: '重建中',
  migrating: '迁移中',
  locked: '已锁定',
  failed: '失败',
  ready: '就绪',
  unknown: '未知',
}

export function displayTime(value) {
  if (!value)
    return '—'
  const time = new Date(value)
  return Number.isFinite(time.getTime()) ? new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short' }).format(time) : String(value)
}
