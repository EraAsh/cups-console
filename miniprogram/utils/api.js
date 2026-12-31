const MESSAGES = {
  UNAUTHORIZED: '登录已失效，请到设置页重新登录',
  FORBIDDEN: '当前会话无权执行此操作',
  NOT_FOUND: '记录不存在或已过期',
  FILE_TOO_LARGE: '文件超过大小限制',
  RATE_LIMITED: '请求过于频繁，请稍后重试',
  DEVICE_UNAVAILABLE: '设备暂不可用，请检查连接后重试',
  HTTPS_REQUIRED: '请使用 HTTPS 连接服务器'
}
const state = { server: '', access: '', refresh: '' }

function loadState() {
  state.server = wx.getStorageSync('server') || ''
  state.access = wx.getStorageSync('access_token') || ''
  state.refresh = wx.getStorageSync('refresh_token') || ''
  return state
}
function saveSession(tokens) {
  state.access = tokens.access_token
  state.refresh = tokens.refresh_token
  wx.setStorageSync('access_token', state.access)
  wx.setStorageSync('refresh_token', state.refresh)
}
function clearSession() {
  state.access = ''
  state.refresh = ''
  wx.removeStorageSync('access_token')
  wx.removeStorageSync('refresh_token')
}
function normalizeServer(v) {
  const s = String(v || '').trim().replace(/\/+$/, '')
  if (!/^https?:\/\/[^/\s]+/i.test(s)) throw new Error('服务器地址需以 http:// 或 https:// 开头')
  return s
}
function setServer(v) { state.server = normalizeServer(v); wx.setStorageSync('server', state.server); clearSession() }
function errorMessage(err) {
  const code = err && err.code
  return MESSAGES[code] || (err && err.message) || '请求失败，请检查网络后重试'
}
function raw(path, options) {
  options = options || {}
  return new Promise((resolve, reject) => {
    const base = loadState().server
    if (!base) return reject({ code: 'NO_SERVER', message: '请先到设置页填写服务器地址' })
    const header = Object.assign({ 'Content-Type': 'application/json' }, options.header || {})
    if (state.access && !options.anonymous) header.Authorization = 'Bearer ' + state.access
    wx.request({
      url: base + '/api/v1/miniprogram' + path,
      method: options.method || 'GET',
      data: options.data,
      header,
      timeout: options.timeout || 20000,
      success(res) {
        if (res.statusCode >= 200 && res.statusCode < 300) return resolve(res.data)
        const body = res.data || {}
        reject({ status: res.statusCode, code: body.code || 'HTTP_' + res.statusCode, message: body.message || '请求未完成' })
      },
      fail(err) { reject({ code: 'NETWORK', message: '无法连接服务器，请检查地址和网络', detail: err }) }
    })
  })
}
function refresh() {
  if (!state.refresh) return Promise.reject({ code: 'UNAUTHORIZED' })
  return raw('/auth/refresh', { method: 'POST', data: { refresh_token: state.refresh }, anonymous: true })
    .then(res => { saveSession(res); return res })
}
function request(path, options) {
  loadState()
  return raw(path, options).catch(err => {
    if (err.status === 401 && state.refresh && !(options && options.anonymous) && !(options && options.retried)) {
      return refresh().then(() => request(path, Object.assign({}, options, { retried: true })))
    }
    return Promise.reject(err)
  })
}
function login(username, password) {
  loadState()
  if (!state.server) return Promise.reject({ code: 'NO_SERVER', message: '请先填写服务器地址' })
  return raw('/auth/login', { method: 'POST', data: { username, password }, anonymous: true })
    .then(res => { saveSession(res); return res })
}
function logout() {
  loadState()
  if (!state.access) { clearSession(); return Promise.resolve() }
  return raw('/auth/logout', { method: 'POST' }).catch(() => {}).then(() => clearSession())
}
function upload(path, filePath) {
  loadState()
  return new Promise((resolve, reject) => {
    if (!state.server) return reject({ code: 'NO_SERVER', message: '请先填写服务器地址' })
    wx.uploadFile({
      url: state.server + '/api/v1/miniprogram' + path,
      filePath, name: 'file',
      header: { Authorization: 'Bearer ' + state.access },
      timeout: 60000,
      success(res) {
        let body = {}
        try { body = JSON.parse(res.data || '{}') } catch (e) {}
        if (res.statusCode >= 200 && res.statusCode < 300) return resolve(body)
        reject({ status: res.statusCode, code: body.code || 'HTTP_' + res.statusCode, message: body.message || '上传失败' })
      },
      fail() { reject({ code: 'NETWORK', message: '上传中断，请检查网络后重试' }) }
    })
  })
}
function download(path) {
  loadState()
  return new Promise((resolve, reject) => {
    if (!state.server) return reject({ code: 'NO_SERVER', message: '请先填写服务器地址' })
    wx.downloadFile({
      url: state.server + '/api/v1/miniprogram' + path,
      header: { Authorization: 'Bearer ' + state.access },
      timeout: 60000,
      success(res) {
        if (res.statusCode >= 200 && res.statusCode < 300) return resolve(res.tempFilePath)
        reject({ status: res.statusCode, message: '下载失败，请稍后重试' })
      },
      fail() { reject({ code: 'NETWORK', message: '下载中断，请检查网络后重试' }) }
    })
  })
}
module.exports = { MESSAGES, state, loadState, saveSession, clearSession, normalizeServer, setServer, errorMessage, request, login, logout, refresh, upload, download }
