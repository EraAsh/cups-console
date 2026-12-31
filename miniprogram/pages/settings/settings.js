const api = require('../../utils/api')
Page({
  data: { theme: 'light', themeNames: ['跟随系统', '浅色', '深色'], themeValues: ['auto', 'light', 'dark'], themeIndex: 0, server: '', username: '', password: '', loggedIn: false, busy: false, message: '', error: '' },
  onShow() {
    const theme = wx.getStorageSync('theme') || 'auto'
    this.setData({
      theme: wx.getStorageSync('themeResolved') || 'light',
      server: wx.getStorageSync('server') || '',
      loggedIn: !!wx.getStorageSync('access_token'),
      themeIndex: Math.max(0, this.data.themeValues.indexOf(theme))
    })
  },
  onServer(e) { this.setData({ server: e.detail.value, error: '', message: '' }) },
  onUser(e) { this.setData({ username: e.detail.value }) },
  onPass(e) { this.setData({ password: e.detail.value }) },
  onTheme(e) {
    const index = Number(e.detail.value), value = this.data.themeValues[index]
    wx.setStorageSync('theme', value)
    getApp().applyTheme(value)
    this.setData({ themeIndex: index, theme: wx.getStorageSync('themeResolved') || 'light' })
  },
  login() {
    if (this.data.busy) return
    let server
    try { server = api.normalizeServer(this.data.server) } catch (err) { return this.setData({ error: err.message }) }
    if (!this.data.username || !this.data.password) return this.setData({ error: '请填写账号和密码' })
    this.setData({ busy: true, error: '', message: '' })
    try { api.setServer(server) } catch (err) { return this.setData({ busy: false, error: err.message }) }
    api.login(this.data.username, this.data.password).then(() => {
      this.setData({ loggedIn: true, message: '登录成功，可以返回首页查看设备状态。', password: '' })
    }).catch(e => this.setData({ error: api.errorMessage(e) })).then(() => this.setData({ busy: false }))
  },
  test() {
    let server
    try { server = api.normalizeServer(this.data.server) } catch (err) { return this.setData({ error: err.message }) }
    this.setData({ busy: true, error: '', message: '' })
    wx.request({ url: server + '/api/v1/health', method: 'GET', timeout: 8000,
      success: res => this.setData({ message: res.statusCode === 200 ? '服务器可达，可以登录。' : '服务器返回异常状态，请检查地址。', error: res.statusCode === 200 ? '' : '无法正常连接服务器' }),
      fail: () => this.setData({ error: '无法连接服务器，请检查地址和网络' }),
      complete: () => this.setData({ busy: false }) })
  },
  logout() {
    this.setData({ busy: true })
    api.logout().then(() => this.setData({ loggedIn: false, message: '已退出当前账号。' })).then(() => this.setData({ busy: false }))
  }
})
