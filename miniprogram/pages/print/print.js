const api = require('../../utils/api')
Page({
  data: {
    theme: 'light', printers: [], printerNames: [], printerIndex: 0,
    paperNames: ['打印机默认', 'A4', 'A5', 'Letter'], paperValues: ['', 'iso_a4_210x297mm', 'iso_a5_148x210mm', 'na_letter_8.5x11in'], paperIndex: 0,
    copies: 1, colorNames: ['黑白', '彩色'], colorValues: ['monochrome', 'color'], colorIndex: 0,
    duplexNames: ['单面', '双面长边', '双面短边'], duplexValues: ['none', 'long-edge', 'short-edge'], duplexIndex: 0,
    presetNames: ['不使用'], presets: [], presetIndex: 0, extra: {}, fileName: '', filePath: '', busy: false, busyText: '提交打印', message: '', error: ''
  },
  onShow() {
    this.setData({ theme: wx.getStorageSync('themeResolved') || 'light' })
    if (this.data.busy) return
    api.request('/presets').then(r => {
      const presets = r.presets || []
      if (!this.data.presetIndex) this.setData({ presets, presetNames: ['不使用'].concat(presets.map(x => x.name)) })
    }).catch(e => this.setData({ error: '预设：' + api.errorMessage(e) }))
    const old = this.data.printerNames[this.data.printerIndex]
    return api.request('/devices').then(d => {
      const printers = d.printers || []
      const index = printers.findIndex(p => p.name === old)
      if (old && index < 0) this.setData({ previewPath: '', ready: false })
      this.setData({ printerIndex: Math.max(0, index), printers, printerNames: printers.map(p => p.name) })
    }).catch(e => this.setData({ error: api.errorMessage(e) }))
  },
  onPreset(e) {
    if (this.data.busy) return
    const presetIndex = Number(e.detail.value), item = this.data.presets[presetIndex - 1]
    const o = item ? item.options : {}
    if (o.watermark) return this.setData({ error: '小程序暂不支持水印预设' })
    const extra = {}
    for (const key of ['custom_paper','paper_type','tray','orientation','scale','scale_percent','page_ranges','margins']) {
      if (o[key]) extra[key] = o[key]
    }
    const paperValues = this.data.paperValues.slice(0, 4), paperNames = this.data.paperNames.slice(0, 4)
    if (o.paper && !paperValues.includes(o.paper)) { paperValues.push(o.paper); paperNames.push(o.paper) }
    this.setData({ presetIndex, extra, paperNames, paperValues, paperIndex: paperValues.indexOf(o.paper || ''), copies: o.copies || 1,
      colorIndex: o.color === 'color' ? 1 : 0, duplexIndex: Math.max(0, this.data.duplexValues.indexOf(o.duplex)), error: '' })
  },
  chooseFile() {
    if (this.data.busy) return
    wx.chooseMessageFile({ count: 1, type: 'file', extension: ['pdf', 'png', 'jpg', 'jpeg', 'txt'], success: res => {
      const f = res.tempFiles && res.tempFiles[0]
      if (f) this.setData({ fileName: f.name, filePath: f.path, error: '', message: '' })
    } })
  },
  onPrinter(e) { if (!this.data.busy) this.setData({ ready: false, previewPath: '', printerIndex: Number(e.detail.value) }) },
  onPaper(e) { const extra = Object.assign({}, this.data.extra); delete extra.custom_paper; this.setData({ extra, paperIndex: Number(e.detail.value) }) },
  onColor(e) { this.setData({ colorIndex: Number(e.detail.value) }) },
  onDuplex(e) { this.setData({ duplexIndex: Number(e.detail.value) }) },
  inc() { this.setData({ copies: Math.min(99, this.data.copies + 1) }) },
  dec() { this.setData({ copies: Math.max(1, this.data.copies - 1) }) },
  submit() {
    if (this.data.busy) return
    const printer = this.data.printers[this.data.printerIndex]
    if (!printer) return this.setData({ error: '请选择打印队列' })
    if (!this.data.filePath) return this.setData({ error: '请先选择文件' })
    const paper = this.data.paperValues[this.data.paperIndex]
    const summary = `队列：${printer.name}\n份数：${this.data.copies}，${this.data.colorNames[this.data.colorIndex]}，${this.data.duplexNames[this.data.duplexIndex]}${paper ? '\n纸张：' + this.data.paperNames[this.data.paperIndex] : ''}`
    this.setData({ busy: true, busyText: '等待确认…' })
    wx.showModal({ fail: () => this.setData({ busy: false }), title: '确认提交打印', content: this.data.fileName + '\n' + summary + '\n预设：' + this.data.presetNames[this.data.presetIndex], confirmText: '提交', success: r => { if (r.confirm) this.doSubmit(printer); else this.setData({ busy: false }) } })
  },
  doSubmit(printer) {
    const paper = this.data.paperValues[this.data.paperIndex]
    const body = { file_id: '', printer: printer.name, copies: this.data.copies, color: this.data.colorValues[this.data.colorIndex], duplex: this.data.duplexValues[this.data.duplexIndex] }
    Object.assign(body, this.data.extra)
    if (paper) body.paper = paper
    this.setData({ busy: true, busyText: '正在上传…', error: '', message: '' })
    api.upload('/files', this.data.filePath).then(file => {
      if (!file.id) throw new Error('上传未返回文件编号')
      body.file_id = file.id
      this.setData({ filePath: '', fileName: '' })
      this.setData({ busyText: '正在提交…' })
      return api.request('/print-jobs', { method: 'POST', data: body })
    }).then(res => {
      const job = res.job || {}
      this.setData({ message: `任务已提交（${job.id ? job.id.slice(0, 8) : '已受理'}），请到任务页查看进度。` })
    }).catch(e => {
      this.setData({ error: api.errorMessage(e) + '。如已上传成功，请先到任务页确认，避免重复提交。' })
    }).then(() => this.setData({ busy: false, busyText: '提交打印' }))
  }
})
