const api = require('../../utils/api')
Page({
  data: { theme: 'light', printers: [], printerNames: [], printerIndex: 0, frontPath: '', backPath: '', sessionId: '', previewPath: '', busy: false, busyText: '', message: '', error: '' },
  onShow() {
    this.setData({ theme: wx.getStorageSync('themeResolved') || 'light' })
    if (this.data.busy) return
    const old = this.data.printerNames[this.data.printerIndex]
    return api.request('/devices').then(d => {
      const printers = d.printers || []
      const index = printers.findIndex(p => p.name === old)
      if (old && index < 0) this.setData({ previewPath: '', ready: false })
      this.setData({ printerIndex: Math.max(0, index), printers, printerNames: printers.map(p => p.name) })
    }).catch(e => this.setData({ error: api.errorMessage(e) }))
  },
  onPrinter(e) { if (!this.data.busy) this.setData({ ready: false, previewPath: '', printerIndex: Number(e.detail.value) }) },
  pick(side) {
    if (this.data.busy) return
    this.previewing = true
    wx.chooseMedia({ complete: () => { this.previewing = false }, count: 1, mediaType: ['image'], sourceType: ['camera', 'album'], sizeType: ['compressed'], success: res => {
      const p = res.tempFiles && res.tempFiles[0] && res.tempFiles[0].tempFilePath
      if (!p) return
      const patch = side === 'front' ? { frontPath: p } : { backPath: p }
      this.setData(Object.assign({ ready: false, previewPath: '', message: '', error: '' }, patch))
    } })
  },
  pickFront() { this.pick('front') },
  pickBack() { this.pick('back') },
  ensureSession() {
    if (this.data.sessionId) return Promise.resolve(this.data.sessionId)
    return api.request('/idcards', { method: 'POST', data: {} }).then(r => {
      const id = r.session && r.session.id
      if (!id) throw { message: '无法创建证件会话' }
      this.setData({ sessionId: id })
      return id
    })
  },
  generate() {
    if (!this.data.frontPath || !this.data.backPath) return
    if (this.data.busy) return
    const printer = this.data.printers[this.data.printerIndex]
    if (!printer) return this.setData({ error: '请选择打印队列' })
    this.setData({ busy: true, ready: false, busyText: '正在生成排版…', error: '', message: '', previewPath: '' })
    this.ensureSession().then(id =>
      api.upload(`/idcards/${id}/front/image`, this.data.frontPath)
        .then(() => api.upload(`/idcards/${id}/back/image`, this.data.backPath))
        .then(() => api.request(`/idcards/${id}/layout`, { method: 'POST', data: { printer: printer.name, layout: { paper: 'iso_a4_210x297mm', arrangement: 'same-page-vertical' } } }))
        .then(() => api.download(`/idcards/${id}/layout-preview`))
        .then(p => { this.setData({ previewPath: p, message: '排版已生成，请核对预览后确认打印。' }) })
    ).catch(e => this.setData({ error: api.errorMessage(e) })).then(() => this.setData({ busy: false, busyText: '' }))
  },
  loaded(e) { if (e.currentTarget.dataset.path === this.data.previewPath) this.setData({ ready: true }) },
  submit() {
    if (this.data.busy || !this.data.ready || !this.data.previewPath || !this.data.sessionId) return
    const printer = this.data.printers[this.data.printerIndex]
    if (!printer) return
    this.setData({ busy: true })
    wx.showModal({ fail: () => this.setData({ busy: false }), title: '确认打印身份证', content: `队列：${printer.name}\nA4 单张排版，确认提交？`, confirmText: '打印', success: r => {
      if (!r.confirm || !this.data.ready) return this.setData({ busy: false })
      this.setData({ busy: true, ready: false, previewPath: '', busyText: '正在提交打印…', error: '', message: '' })
      api.request(`/idcards/${this.data.sessionId}/print`, { method: 'POST', data: { printer: printer.name, color: 'monochrome', layout: { paper: 'iso_a4_210x297mm', arrangement: 'same-page-vertical' } } })
        .then(res => this.setData({ sessionId: res.temp_deleted ? '' : this.data.sessionId, frontPath: '', backPath: '', message: '已提交打印，请到任务页查看进度。' }))
        .catch(e => this.setData({ error: api.errorMessage(e) + '。请先到任务页确认，避免重复提交。' }))
        .then(() => this.setData({ busy: false, busyText: '' }))
    } })
  },
  previewImage() { if (!this.data.previewPath) return; this.previewing = true; wx.previewImage({ complete: () => { this.previewing = false }, urls: [this.data.previewPath] }) },
  async reset() {
    if (this.data.busy) return
    const id = this.data.sessionId
    this.setData({ busy: true, ready: false, frontPath: '', backPath: '', previewPath: '', message: '', error: '' })
    try {
      if (id) await api.request(`/idcards/${id}`, { method: 'DELETE' })
      this.setData({ sessionId: '' })
    } catch (e) {
      if (e.status === 404) this.setData({ sessionId: '' })
      else this.setData({ error: '服务端清理失败，请重试清空：' + api.errorMessage(e) })
    } finally { this.setData({ busy: false }) }
  },
  onHide() { if (!this.data.busy && this.data.sessionId && !this.previewing) this.reset() },
  onUnload() { if (!this.data.busy) this.reset() }
})
