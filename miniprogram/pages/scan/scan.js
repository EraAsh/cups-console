const api = require('../../utils/api')
Page({
  data: {
    theme: 'light', scanners: [], scannerNames: [], scannerIndex: 0, printerNames: [], printerIndex: 0, copies: 1, ready: false, copied: false, copyError: '',
    modeNames: ['彩色', '灰度', '黑白'], modeValues: ['color', 'gray', 'bw'], modeIndex: 0,
    resNames: ['150 dpi', '200 dpi', '300 dpi', '600 dpi'], resValues: [150, 200, 300, 600], resIndex: 2,
    paperNames: ['A4', 'A5'], paperValues: ['a4', 'a5'], paperIndex: 0,
    fmtNames: ['PDF', 'JPG', 'PNG'], fmtValues: ['pdf', 'jpg', 'png'], fmtIndex: 0,
    busy: false, busyText: '正在扫描…', scanning: false, cancelling: false, jobId: '', completed: false, pageCount: 0, previewPath: '', message: '', error: ''
  },
  onShow() {
    this.setData({ theme: wx.getStorageSync('themeResolved') || 'light' })
    if (this.data.busy) return
    const old = this.data.printerNames[this.data.printerIndex]
    api.request('/devices').then(d => {
      const printerNames = (d.printers || []).map(x => x.name)
      this.setData({ printerNames, printerIndex: Math.max(0, printerNames.indexOf(old)), copyError: '' })
    }).catch(e => this.setData({ printerNames: [], copyError: api.errorMessage(e) }))
    return api.request('/scanners').then(s => {
      const scanners = (s.scanners || []).filter(x => x.online !== false)
      const old = this.data.scanners[this.data.scannerIndex]
      this.setData({ scannerIndex: Math.max(0, scanners.findIndex(x => old && old.id === x.id)), scanners, scannerNames: scanners.map(x => x.name) })
    }).catch(e => this.setData({ error: api.errorMessage(e) }))
  },
  onScanner(e) { this.setData({ scannerIndex: Number(e.detail.value) }) },
  onMode(e) { this.setData({ modeIndex: Number(e.detail.value) }) },
  onRes(e) { this.setData({ resIndex: Number(e.detail.value) }) },
  onPaper(e) { this.setData({ paperIndex: Number(e.detail.value) }) },
  onFmt(e) { this.setData({ fmtIndex: Number(e.detail.value) }) },
  start() {
    if (this.data.busy) return
    const scanner = this.data.scanners[this.data.scannerIndex]
    if (!scanner) return this.setData({ error: '未检测到扫描仪，请连接设备后下拉刷新' })
    const body = { scanner: scanner.id, source: 'flatbed', mode: this.data.modeValues[this.data.modeIndex], resolution: this.data.resValues[this.data.resIndex], paper: this.data.paperValues[this.data.paperIndex], format: this.data.fmtValues[this.data.fmtIndex] }
    this.setData({ jobId: '', ready: false, copied: false, scanFormat: body.format, copies: 1, busy: true, busyText: '正在扫描…', scanning: true, error: '', message: '扫描进行中，请稍候…', previewPath: '', completed: false })
    api.request('/scans', { method: 'POST', data: body }).then(res => {
      const job = res.scan || res
      if (!job.id) throw { message: '扫描任务创建失败' }
      this.setData({ jobId: job.id })
      this.poll(job.id, 0)
    }).catch(e => this.finishError(e))
  },
  poll(id, n) {
    if (!this.data.scanning || this.data.jobId !== id) return
    if (n > 90) return this.finishError({ message: '扫描超时，请检查扫描仪后重试' })
    api.request(`/scans/${id}`).then(res => {
      if (!this.data.scanning || this.data.jobId !== id) return
      const job = res.scan || {}
      if (job.status === 'completed') {
        this.setData({ completed: true, scanning: false, pageCount: (job.pages || []).length, busyText: '正在读取预览…' })
        return api.download(`/scans/${id}/page?n=1`).then(p => {
          this.setData({ previewPath: p, scanning: false, busy: false, message: '扫描已完成，可预览并打开扫描件。' })
        })
      }
      if (job.status === 'failed' || job.status === 'cancelled') {
        return this.finishError({ message: job.error || '扫描未完成，请检查设备后重试' })
      }
      this.timer = setTimeout(() => this.poll(id, n + 1), 2000)
    }).catch(e => this.finishError(e))
  },
  finishError(e) { this.setData({ scanning: false, busy: false, error: api.errorMessage(e), message: '' }) },
  onUnload() { clearTimeout(this.timer); this.dead = true },
  async cancel() {
    const id = this.data.jobId
    if (!id || !this.data.scanning || this.data.cancelling) return
    this.setData({ cancelling: true })
    try {
      await api.request(`/scans/${id}/cancel`, { method: 'POST', data: {} })
      if (this.data.scanning && this.data.jobId === id) {
        clearTimeout(this.timer)
        this.setData({ scanning: false, busy: false, message: '已请求取消扫描。' })
      }
    } catch (e) { this.setData({ error: api.errorMessage(e) }) }
    finally { this.setData({ cancelling: false }) }
  },
  loaded(e) { if (e.currentTarget.dataset.path === this.data.previewPath) this.setData({ ready: true }) },
  broken() { this.setData({ ready: false, error: '预览加载失败，暂不能复印' }) },
  onPrinter(e) { if (!this.data.busy) this.setData({ printerIndex: Number(e.detail.value) }) },
  inc() { if (!this.data.busy) this.setData({ copies: Math.min(99, this.data.copies + 1) }) },
  dec() { if (!this.data.busy) this.setData({ copies: Math.max(1, this.data.copies - 1) }) },
  async copy() {
    const d = this.data, printer = d.printerNames[d.printerIndex], id = d.jobId, copies = d.copies
    if (d.busy || d.copied || !d.completed || !d.ready || !d.previewPath || !printer || !id) return
    this.setData({ busy: true, busyText: '确认复印中…', copyError: '' })
    try {
      const ok = await new Promise((resolve, reject) => wx.showModal({ title: '确认复印', content: `${printer} · 黑白单面 · 全部 ${d.pageCount} 页 × ${copies} 份，已核对预览？`, success: r => resolve(r.confirm), fail: reject }))
      if (!ok || this.dead || !d.ready || d.jobId !== id || printer !== d.printerNames[d.printerIndex] || copies !== d.copies) return
      this.setData({ copied: true, busyText: '正在提交复印…' })
      await api.request(`/scans/${id}/copy`, { method: 'POST', data: { printer, copies, color: 'monochrome', duplex: 'none' } })
      this.setData({ message: '复印已提交，请到任务页查看。' })
    } catch (e) { this.setData({ copyError: '复印：' + api.errorMessage(e) + '。请先核对任务记录。' }) }
    finally { this.setData({ busy: false }) }
  },
  async openDoc() {
    const { jobId, completed, busy, scanFormat } = this.data
    if (!completed || !jobId || busy) return
    this.setData({ busy: true, busyText: '正在下载…', error: '' })
    try {
      const pdf = scanFormat === 'pdf'
      const filePath = await api.download(`/scans/${jobId}/download?format=${scanFormat}${pdf ? '' : '&page=1'}`)
      if (this.dead) return
      const fail = () => this.setData({ error: '无法打开扫描件' })
      if (pdf) wx.openDocument({ filePath, fileType: 'pdf', showMenu: true, fail })
      else wx.previewImage({ urls: [filePath], fail })
    } catch (e) { this.setData({ error: api.errorMessage(e) }) }
    finally { this.setData({ busy: false }) }
  }
})
