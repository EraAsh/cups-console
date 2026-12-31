const STATUS = { uploaded: '已上传', submitting: '提交中', queued: '排队中', printing: '打印中', paused: '已暂停', completed: '已完成', cancelled: '已取消', failed: '失败', unknown: '状态未知' }
const KIND = { print: '普通打印', idcard: '身份证', copy: '复印', scan: '扫描', photo: '照片', invoice: '发票' }
function statusName(s) { return STATUS[s] || '处理中' }
function statusClass(s) { return s === 'failed' || s === 'cancelled' ? 'fail' : (s === 'completed' ? '' : 'off') }
function kindName(k) { return KIND[k] || '打印任务' }
function jobActions(job) {
  const a = []
  if (job.status === 'queued' || job.status === 'printing' || job.status === 'paused') a.push({ action: 'cancel', label: '取消', warn: true })
  if (job.status === 'failed' || job.status === 'cancelled') a.push({ action: 'retry', label: '重试' })
  return a
}
module.exports = { statusName, statusClass, kindName, jobActions }
