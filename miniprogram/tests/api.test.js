const http = require('http'), assert = require('assert'), fs = require('fs'), os = require('os'), path = require('path')
const api = require('../utils/api'), fmt = require('../utils/format')
let valid = { access: 'a1', refresh: 'r1' }, uploads = 0, jobs = []
function json(res, code, body) { res.writeHead(code, { 'Content-Type': 'application/json' }); res.end(body === undefined ? '' : JSON.stringify(body)) }
const server = http.createServer((req, res) => {
  let chunks = []
  req.on('data', c => chunks.push(c))
  req.on('end', () => {
    const raw = Buffer.concat(chunks).toString(), auth = req.headers.authorization || ''
    if (req.url === '/api/v1/miniprogram/auth/login') {
      const b = JSON.parse(raw || '{}')
      return b.password === 'p' ? json(res, 200, { access_token: valid.access, refresh_token: valid.refresh, expires_in: 900 }) : json(res, 401, { code: 'UNAUTHORIZED', message: '账号或密码错误' })
    }
    if (req.url === '/api/v1/miniprogram/auth/refresh') {
      const b = JSON.parse(raw || '{}')
      if (b.refresh_token !== valid.refresh) return json(res, 401, { code: 'UNAUTHORIZED', message: '会话已过期' })
      valid = { access: 'a2', refresh: 'r2' }
      return json(res, 200, { access_token: valid.access, refresh_token: valid.refresh })
    }
    if (auth !== 'Bearer ' + valid.access) return json(res, 401, { code: 'UNAUTHORIZED', message: '会话失效' })
    if (req.url === '/api/v1/miniprogram/auth/logout') { res.writeHead(204); return res.end() }
    if (req.url === '/api/v1/miniprogram/devices') return json(res, 200, { printers: [{ name: 'fixture', state: 'idle' }] })
    if (req.url === '/api/v1/miniprogram/files') { if ((req.headers['content-type'] || '').startsWith('multipart/')) uploads++; return json(res, 201, { id: 'f1', filename: 'a.txt', size: raw.length }) }
    if (req.url === '/api/v1/miniprogram/print-jobs' && req.method === 'GET') return json(res, 200, { jobs })
    if (req.url === '/api/v1/miniprogram/print-jobs' && req.method === 'POST') { jobs.unshift({ id: 'j1', status: 'queued', filename: 'a.txt', printer: 'fixture' }); return json(res, 201, { job: jobs[0] }) }
    if (req.url === '/api/v1/miniprogram/print-jobs/j1/cancel') return json(res, 200, { job: { id: 'j1', status: 'cancelled' } })
    json(res, 404, { code: 'NOT_FOUND', message: '不存在' })
  })
})
const store = {}
const filePath = path.join(os.tmpdir(), 'cups-mini-sample.txt'); fs.writeFileSync(filePath, 'hello')
global.wx = {
  getStorageSync: k => store[k] || '', setStorageSync: (k, v) => { store[k] = v }, removeStorageSync: k => { delete store[k] },
  request(o) {
    const u = new URL(o.url), body = o.data === undefined ? undefined : JSON.stringify(o.data)
    const req = http.request({ hostname: u.hostname, port: u.port, path: u.pathname + u.search, method: o.method, headers: Object.assign({}, o.header, body ? { 'Content-Length': Buffer.byteLength(body) } : {}) }, res => {
      let s = ''; res.on('data', c => s += c); res.on('end', () => { let d = s; try { d = s ? JSON.parse(s) : {} } catch (e) {} o.success && o.success({ statusCode: res.statusCode, data: d }) })
    }); req.on('error', e => o.fail && o.fail(e)); if (body) req.write(body); req.end()
  },
  uploadFile(o) {
    const u = new URL(o.url), boundary = '----cupsmini', data = fs.readFileSync(o.filePath)
    const head = Buffer.from(`--${boundary}\r\nContent-Disposition: form-data; name="${o.name}"; filename="sample.txt"\r\nContent-Type: text/plain\r\n\r\n`)
    const tail = Buffer.from(`\r\n--${boundary}--\r\n`), payload = Buffer.concat([head, data, tail])
    const req = http.request({ hostname: u.hostname, port: u.port, path: u.pathname, method: 'POST', headers: { Authorization: o.header.Authorization, 'Content-Type': 'multipart/form-data; boundary=' + boundary, 'Content-Length': payload.length } }, res => {
      let s = ''; res.on('data', c => s += c); res.on('end', () => o.success && o.success({ statusCode: res.statusCode, data: s }))
    }); req.on('error', e => o.fail && o.fail(e)); req.end(payload)
  },
  downloadFile(o) { o.fail && o.fail(new Error('mock')) }
}
server.listen(0, '127.0.0.1', async () => {
  const base = 'http://127.0.0.1:' + server.address().port
  try {
    assert.equal(api.normalizeServer(' http://host:1/ '), 'http://host:1')
    assert.throws(() => api.normalizeServer('ftp://x'))
    store.server = base; api.loadState()
    await api.login('u', 'wrong').then(() => assert.fail('should reject'), e => assert.equal(e.code, 'UNAUTHORIZED'))
    await api.login('u', 'p')
    assert.equal(store.access_token, 'a1')
    const r = await api.request('/files', { method: 'POST', data: { x: 1 } })
    assert.equal(r.id, 'f1'); assert.equal(uploads, 0)
    const up = await api.upload('/files', filePath); assert.equal(up.id, 'f1'); assert.equal(uploads, 1)
    // server expires access token; refresh must rotate and retry once
    valid = { access: 'rotated', refresh: 'r1' }
    store.access_token = 'expired'
    const d = await api.request('/devices')
    assert.equal(d.printers[0].name, 'fixture'); assert.equal(store.access_token, 'a2'); assert.equal(store.refresh_token, 'r2')
    const job = await api.request('/print-jobs', { method: 'POST', data: { file_id: 'f1', printer: 'fixture' } })
    assert.equal(job.job.status, 'queued')
    const list = await api.request('/print-jobs'); assert.equal(list.jobs.length, 1)
    const cancelled = await api.request('/print-jobs/j1/cancel', { method: 'POST', data: {} }); assert.equal(cancelled.job.status, 'cancelled')
    await api.logout(); assert.equal(store.access_token, undefined)
    assert.equal(fmt.statusName('completed'), '已完成'); assert.equal(fmt.kindName('idcard'), '身份证')
    assert.equal(fmt.jobActions({ status: 'printing' })[0].action, 'cancel'); assert.equal(fmt.jobActions({ status: 'failed' })[0].action, 'retry')
    assert.equal(api.errorMessage({ code: 'RATE_LIMITED' }), '请求过于频繁，请稍后重试')
    console.log('miniprogram API client mock: OK')
  } finally { server.close(); fs.unlinkSync(filePath) }
})
