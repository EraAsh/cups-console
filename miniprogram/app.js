const api = require('./utils/api')
App({
  globalData: { theme: 'auto' },
  onLaunch() {
    const saved = wx.getStorageSync('theme') || 'auto'
    this.applyTheme(saved)
    wx.onThemeChange && wx.onThemeChange(() => {
      if ((wx.getStorageSync('theme') || 'auto') === 'auto') this.applyTheme('auto')
    })
  },
  applyTheme(theme) {
    this.globalData.theme = theme
    const dark = theme === 'dark' || (theme === 'auto' && wx.getSystemInfoSync().theme === 'dark')
    wx.setStorageSync('themeResolved', dark ? 'dark' : 'light')
    wx.setNavigationBarColor && wx.setNavigationBarColor({
      frontColor: dark ? '#ffffff' : '#000000',
      backgroundColor: dark ? '#1b272e' : '#ffffff'
    })
    const pages = getCurrentPages()
    pages.forEach(p => p.onTheme && p.onTheme(theme))
  },
  api
})
