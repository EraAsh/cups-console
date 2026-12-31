const api = require('../../utils/api')
const fmt = require('../../utils/format')
Page({
  data: { theme: 'light', jobs: [], busy: false, error: '' },
  onShow() { this.setData({ theme: wx.getStorageSync('themeResolved') || 'light' }); this.reload() },
  onPullDownRefresh() { this.reload().then(() => wx.stopPullDownRefresh()) },
  reload() {
    this.setData({ busy: true, error: '' })
    return api.request('/print-jobs').then(r => {
      const jobs = (r.jobs || []).map(j => Object.assign({}, j, { statusName: fmt.statusName(j.status), statusClass: fmt.statusClass(j.status), kindLabel: fmt.kindName(j.kind), actions: fmt.jobActions(j), busy: false }))
      this.setData({ jobs })
    }).catch(e => this.setData({ error: api.errorMessage(e) })).then(() => this.setData({ busy: false }))
  },
  act(e) {
    if (this.data.busy || this.data.acting) return
    const id = e.currentTarget.dataset.id, action = e.currentTarget.dataset.action
    const label = action === 'cancel' ? '取消任务' : '重试任务'
    this.setData({ acting: true, actionError: '' })
    wx.showModal({ fail: () => this.setData({ acting: false }), title: label, content: action === 'retry' ? '重试会重新提交到打印机，确认继续？' : '确认取消该任务？', success: r => {
      if (!r.confirm) return this.setData({ acting: false })
      const jobs = this.data.jobs.map(j => j.id === id ? Object.assign({}, j, { busy: true }) : j)
      this.setData({ jobs })
      api.request(`/print-jobs/${id}/${action}`, { method: 'POST', data: {} }).catch(err => this.setData({ actionError: label + '失败：' + api.errorMessage(err) })).then(() => this.reload()).then(() => this.setData({ acting: false }))
    } })
  }
})
