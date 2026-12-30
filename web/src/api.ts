export class ApiError extends Error {
  status: number
  offline: boolean
  constructor(message: string, status = 0, offline = false) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.offline = offline
  }
}

type UnauthorizedHandler = () => void

let unauthorizedHandler: UnauthorizedHandler | null = null

export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  unauthorizedHandler = handler
}

export interface FetchOptions extends Omit<RequestInit, 'body'> {
  body?: BodyInit | Record<string, unknown> | null
  timeoutMs?: number
}

export async function rawFetch(path: string, options: FetchOptions = {}): Promise<Response> {
  const { timeoutMs = 30000, body, headers, ...rest } = options
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeoutMs)
  const isJsonBody = body !== undefined && body !== null && !(body instanceof FormData) && typeof body !== 'string'
  const finalHeaders: Record<string, string> = {}
  new Headers(headers).forEach((value, key) => {
    finalHeaders[key] = value
  })
  if (isJsonBody && !('Content-Type' in finalHeaders)) {
    finalHeaders['Content-Type'] = 'application/json'
  }
  if (body === undefined || body === null) {
    delete (rest as { body?: unknown }).body
  }
  let response: Response
  try {
    response = await fetch(`/api/v1${path}`, {
      credentials: 'include',
      ...rest,
      headers: finalHeaders,
      body: body === undefined || body === null ? undefined : isJsonBody ? JSON.stringify(body) : (body as BodyInit),
      signal: rest.signal ?? controller.signal,
    })
  } catch (error) {
    clearTimeout(timer)
    const aborted = error instanceof DOMException && error.name === 'AbortError'
    throw new ApiError(aborted ? '请求超时，请稍后重试' : '无法连接服务，请检查网络或服务状态', 0, true)
  }
  clearTimeout(timer)
  if (response.status === 401 && !(path === '/session' && options.method === 'POST')) {
    unauthorizedHandler?.()
    throw new ApiError('会话已过期，请重新登录', 401)
  }
  return response
}

async function readError(response: Response): Promise<string> {
  try {
    const data = (await response.json()) as { error?: string; message?: string }
    return data.error || data.message || `请求失败（${response.status}）`
  } catch {
    return `请求失败（${response.status}）`
  }
}

export async function api<T>(path: string, options: FetchOptions = {}): Promise<T> {
  const response = await rawFetch(path, options)
  if (!response.ok) {
    throw new ApiError(await readError(response), response.status)
  }
  if (response.status === 204) {
    return undefined as T
  }
  try {
    return (await response.json()) as T
  } catch {
    throw new ApiError('服务返回了无效响应', response.status)
  }
}

export async function apiBlob(path: string, options: FetchOptions = {}): Promise<Blob> {
  const response = await rawFetch(path, options)
  if (!response.ok) {
    throw new ApiError(await readError(response), response.status)
  }
  return response.blob()
}

export async function downloadFromApi(path: string, filename: string): Promise<void> {
  const blob = await apiBlob(path)
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return '操作失败'
}

export function isOfflineError(error: unknown): boolean {
  return error instanceof ApiError && error.offline
}
