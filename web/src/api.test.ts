import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, setUnauthorizedHandler } from './api'

afterEach(() => { vi.unstubAllGlobals(); setUnauthorizedHandler(null) })
describe('API client', () => {
  it('returns parsed JSON with cookie credentials', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ ok: true }), { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)
    await expect(api<{ok:boolean}>('/health')).resolves.toEqual({ ok: true })
    expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ credentials: 'include' })
  })
  it('surfaces server error messages', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: '设备离线' }), { status: 503 })))
    await expect(api('/devices')).rejects.toMatchObject({ message: '设备离线', status: 503 })
  })
  it('marks network failures offline', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('failed')))
    await expect(api('/health')).rejects.toMatchObject({ offline: true, status: 0 })
  })
  it('notifies session expiry on protected 401', async () => {
    const expired = vi.fn()
    setUnauthorizedHandler(expired)
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{}', { status: 401 })))
    await expect(api('/devices')).rejects.toBeInstanceOf(ApiError)
    expect(expired).toHaveBeenCalledOnce()
  })
  it('does not treat invalid login token as expired session', async () => {
    const expired = vi.fn()
    setUnauthorizedHandler(expired)
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{"error":"Token 无效"}', { status: 401 })))
    await expect(api('/session', { method: 'POST', body: { token: 'wrong' } })).rejects.toMatchObject({ status: 401 })
    expect(expired).not.toHaveBeenCalled()
  })
})
