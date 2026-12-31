const api = require('../../utils/api')
Page({
  data: { theme: 'light', server: '', configured: false, connected: false, loading: false, error: '', printerCount: 0, scannerCount: 0, printers: [] },
  onShow() {
    this.setData({ theme: wx.getStorageSync('themeResolved') || 'light', server: wx.getStorageSync('server') || '', configured: !!wx.getStorageSync('server') })
    this.refresh()
  },
  onPullDownRefresh() { this.refresh().then(() => wx.stopPullDownRefresh()) },
  refresh() {
    const server = wx.getStorageSync('server') || ''
    if (!server) return Promise.resolve()
    this.setData({ loading: true, error: '' })
    return Promise.all([api.request('/devices'), api.request('/scanners')]).then(([d, s]) => {
      this.setData({ connected: true, printers: d.printers || [], printerCount: (d.printers || []).length, scannerCount: (s.scanners || []).length })
    }).catch(e => {
      this.setData({ connected: false, error: api.errorMessage(e) })
    }).then(() => this.setData({ loading: false }))
  },
  goPrint() { wx.switchTab({ url: '/pages/print/print' }) },
  goIdcard() { wx.switchTab({ url: '/pages/idcard/idcard' }) },
  goJobs() { wx.switchTab({ url: '/pages/jobs/jobs' }) },
  goScan() { wx.navigateTo({ url: '/pages/scan/scan' }) },
  goSettings() { wx.navigateTo({ url: '/pages/settings/settings' }) }
})
