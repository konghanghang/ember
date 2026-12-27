// 申请审批和实际入群是两个阶段，公开验证页和管理列表共用同一状态语义。
export const joinRequestStatuses: Record<string, {
  label: string
  type: 'warning' | 'info' | 'success' | 'danger'
  message: string
}> = {
  join_delivering: { label: '发送中', type: 'info', message: '验证消息正在送达，请稍后刷新状态。' },
  join_pending: { label: '申请待验证', type: 'warning', message: '完成验证后将处理入群申请。' },
  join_confirm: { label: '待本人确认', type: 'warning', message: '请返回 Telegram Bot 私聊，点击「确认入群」。' },
  join_approving: { label: '审批中', type: 'info', message: '入群申请正在审批中，请稍后查看 Telegram。' },
  join_approved: { label: '已批准', type: 'info', message: '申请已批准，请返回 Telegram 查看入群结果。' },
  join_joined: { label: '已入群', type: 'success', message: '已入群，可以返回 Telegram 群聊。' },
  join_declining: { label: '拒绝中', type: 'info', message: '申请正在处理，验证入口已关闭。' },
  join_declined: { label: '已拒绝', type: 'danger', message: '本次入群申请已拒绝。' },
  join_review: { label: '待核对', type: 'warning', message: '入群申请需要群管理员核对，请联系管理员。' },
  join_superseded: { label: '申请已失效', type: 'info', message: '本次申请已失效，请查看 Bot 最新的验证消息。' },
  join_left: { label: '申请后已退群', type: 'info', message: '已退群，本次申请已结束。' },
  join_paused: { label: '审批暂停', type: 'warning', message: '自动审批已暂停，请联系群管理员。' }
}
