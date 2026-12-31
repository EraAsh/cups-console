import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ScanView from './ScanView.vue'

const scanner = 'sane:/sane:brother4:bus2;dev1'
const scan = { id: 'scan1234', scanner, status: 'completed', progress: 100, pages: ['page-1.png', 'page-2.png'], pdf_ready: true }
const json = (data: object, status = 200) => new Response(JSON.stringify(data), { status })
const wrappers: Array<{ unmount: () => void }> = []
const onPrinted = vi.fn()
function view(copy = false, scanId = '') {
  const wrapper = mount(ScanView, { props: { scanner, printer: 'printer-x', copy, scanId, onPrinted } })
  wrappers.push(wrapper)
  return wrapper
}
function mockFetch() {
  const fetch = vi.fn<(url: string, init: RequestInit) => Promise<Response>>()
  vi.stubGlobal('fetch', fetch)
  return fetch
}
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); onPrinted.mockClear(); vi.unstubAllGlobals(); vi.useRealTimers() })

describe('ScanView', () => {
  it('polls through processing and requires preview confirmation before submitting copy settings', async () => {
    vi.useFakeTimers()
    const job = { id: 'job-1', status: 'queued' }
    const fetch = mockFetch()
      .mockResolvedValueOnce(json({ scan: { ...scan, status: 'queued', progress: 0 } }, 201))
      .mockResolvedValueOnce(json({ scan: { ...scan, status: 'processing', progress: 70 } }))
      .mockResolvedValueOnce(json({ scan }))
      .mockResolvedValueOnce(json({ job }, 201))
    const wrapper = view(true)
    expect(wrapper.text()).toContain('已选择扫描仪')
    expect(wrapper.text()).not.toContain('brother4:')
    await wrapper.get('[data-test="start-scan"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="submit-copy"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(1000)
    expect(wrapper.text()).toContain('正在处理')
    expect(wrapper.get('progress').attributes('value')).toBe('70')
    expect(wrapper.find('[data-test="submit-copy"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(1000)
    expect(wrapper.get('img.scan-preview').attributes('src')).toBe('/api/v1/scans/scan1234/page?n=1')
    await wrapper.get('[data-test="next-page"]').trigger('click')
    expect(wrapper.get('img.scan-preview').attributes('src')).toContain('n=2')
    const options = wrapper.get('.copy-options')
    expect(options.get<HTMLInputElement>('[name="confirm-preview"]').element.disabled).toBe(true)
    await wrapper.get('img.scan-preview').trigger('load')
    await options.get('[name="copies"]').setValue(3)
    await options.get('[name="paper"]').setValue('iso_a5_148x210mm')
    await options.get('[name="color"]').setValue('color')
    await options.get('[name="duplex"]').setValue('long-edge')
    await options.get('[name="orientation"]').setValue('landscape')
    await options.get('[name="scale"]').setValue('custom')
    await options.get('[name="scale_percent"]').setValue(80)
    const submit = options.get<HTMLButtonElement>('[data-test="submit-copy"]')
    expect(submit.element.disabled).toBe(true)
    await submit.trigger('click')
    expect(fetch).toHaveBeenCalledTimes(3)
    await options.get('[name="confirm-preview"]').setValue(true)
    expect(options.get<HTMLButtonElement>('[data-test="submit-copy"]').element.disabled).toBe(false)
    await submit.trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(fetch.mock.calls[3]?.[0]).toBe('/api/v1/scans/scan1234/copy')
    expect(fetch.mock.calls[3]?.[1]).toMatchObject({ method: 'POST', body: JSON.stringify({ printer: 'printer-x', copies: 3, paper: 'iso_a5_148x210mm', color: 'color', duplex: 'long-edge', orientation: 'landscape', scale: 'custom', scale_percent: 80 }) })
    expect(onPrinted.mock.calls).toEqual([[job]])
  })

  it.each([
    ['mode 只能是 color、gray 或 bw', '扫描模式只能选择彩色、灰度或黑白'],
    ['paper=custom 时必须提供 region.width_mm 与 region.height_mm', '自定义纸张必须填写宽度和高度'],
    [`SANE 扫描失败：cannot open ${scanner}`, '无法从扫描仪读取页面'],
  ])('localizes and sanitizes scan errors', async (error, message) => {
    mockFetch().mockResolvedValueOnce(json({ error }, 400))
    const wrapper = view()
    await wrapper.get('[data-test="start-scan"]').trigger('click')
    await vi.waitFor(() => expect(wrapper.get('[role="alert"]').text()).toContain(`扫描错误：${message}`))
    expect(wrapper.text()).not.toContain('brother4:')
  })

  it('encodes Letter as a custom region and runs OCR only after the scan completes', async () => {
    const fetch = mockFetch()
      .mockResolvedValueOnce(json({ scan: { ...scan, params: { source: 'adf', duplex: true, format: 'jpg' }, pdf_ready: false } }, 201))
      .mockResolvedValueOnce(json({ text: '示例文字' }))
    const wrapper = view()
    await wrapper.get('[name="scan-paper"]').setValue('letter')
    await wrapper.get('[name="source"]').setValue('adf')
    await wrapper.get('[name="scan-duplex"]').setValue(true)
    await wrapper.get('[name="skip-blank"]').setValue(true)
    await wrapper.get('[name="mode"]').setValue('bw')
    await wrapper.get('[name="resolution"]').setValue('600')
    await wrapper.get('[name="format"]').setValue('jpg')
    await wrapper.get('[name="ocr"]').setValue(true)
    await wrapper.get('[data-test="start-scan"]').trigger('click')
    await vi.waitFor(() => expect(wrapper.get('.ocr-text').text()).toBe('示例文字'))
    expect(fetch.mock.calls[0]?.[0]).toBe('/api/v1/scans')
    expect(JSON.parse(String(fetch.mock.calls[0]?.[1].body))).toEqual({
      scanner, paper: 'custom', region: { x: 0, y: 0, width_mm: 215.9, height_mm: 279.4 },
      source: 'adf', resolution: 600, mode: 'bw', format: 'jpg', duplex: true, blank_page_removal: true,
    })
    expect(fetch.mock.calls[1]).toEqual(['/api/v1/scans/scan1234/ocr', expect.objectContaining({ method: 'POST', body: '{"lang":"chi_sim+eng"}' })])
    expect(wrapper.text()).toContain('下载本页 JPG')
    expect(wrapper.text()).not.toContain('下载 PDF')
  })

  it('validates a custom region before sending it', async () => {
    const fetch = mockFetch().mockResolvedValueOnce(json({ scan }, 201))
    const wrapper = view()
    await wrapper.get('[name="scan-paper"]').setValue('custom')
    await wrapper.get('[name="width_mm"]').setValue(401)
    await wrapper.get('[data-test="start-scan"]').trigger('click')
    expect(wrapper.get('[role="alert"]').text()).toContain('10–400 毫米')
    expect(fetch).not.toHaveBeenCalled()
    await wrapper.get('[name="width_mm"]').setValue(125.5)
    await wrapper.get('[name="height_mm"]').setValue(200)
    await wrapper.get('[data-test="start-scan"]').trigger('click')
    expect(JSON.parse(String(fetch.mock.calls[0]?.[1].body))).toMatchObject({ paper: 'custom', region: { x: 0, y: 0, width_mm: 125.5, height_mm: 200 } })
  })

  it('preserves an existing scan preview when printing fails', async () => {
    const fetch = mockFetch().mockResolvedValueOnce(json({ scan }))
      .mockResolvedValueOnce(json({ error: `打印失败（扫描已完成）：driver returned ${scanner}` }, 502))
    const wrapper = view(true, scan.id)
    await vi.waitFor(() => expect(wrapper.find('img.scan-preview').exists()).toBe(true))
    await wrapper.get('img.scan-preview').trigger('load')
    await wrapper.get('[name="confirm-preview"]').setValue(true)
    await wrapper.get('[data-test="submit-copy"]').trigger('click')
    await vi.waitFor(() => expect(wrapper.get('[role="alert"]').text()).toBe('复印提交失败：扫描已完成，请检查打印机和打印服务'))
    expect(fetch).toHaveBeenCalledTimes(2)
    expect(wrapper.find('img.scan-preview').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('brother4:')
    expect(onPrinted).not.toHaveBeenCalled()
  })

  it('downloads the selected page with the requested format even when SANE returns PNG', async () => {
    const fetch = mockFetch().mockResolvedValueOnce(json({ scan: { ...scan, params: { format: 'jpg' }, pdf_ready: false } }))
      .mockResolvedValueOnce(new Response('stored PNG', { headers: { 'Content-Type': 'image/png' } }))
    const jpeg = new Blob(['encoded JPG'], { type: 'image/jpeg' })
    const bitmap = { width: 10, height: 10, close: vi.fn() }
    const context = { fillStyle: '', fillRect: vi.fn(), drawImage: vi.fn() }
    const createObjectURL = vi.fn(() => 'blob:scan')
    vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue(bitmap))
    vi.stubGlobal('URL', class extends URL { static createObjectURL = createObjectURL; static revokeObjectURL = vi.fn() })
    const getContext = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(context as unknown as CanvasRenderingContext2D)
    const toBlob = vi.spyOn(HTMLCanvasElement.prototype, 'toBlob').mockImplementation((callback) => callback(jpeg))
    let downloaded = ''
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      downloaded = this.download
    })
    try {
      const wrapper = view(false, scan.id)
      await vi.waitFor(() => expect(wrapper.find('img.scan-preview').exists()).toBe(true))
      await wrapper.get('[data-test="next-page"]').trigger('click')
      await wrapper.findAll('button').find(button => button.text() === '下载本页 JPG')!.trigger('click')
      await vi.waitFor(() => expect(createObjectURL).toHaveBeenCalledWith(jpeg))
      expect(fetch.mock.calls[1]?.[0]).toBe('/api/v1/scans/scan1234/download?format=jpg&page=2')
      expect(toBlob).toHaveBeenCalledWith(expect.any(Function), 'image/jpeg', 0.92)
      expect(downloaded).toBe('scan-scan1234-p2.jpg')
    } finally {
      getContext.mockRestore()
      toBlob.mockRestore()
      click.mockRestore()
    }
  })
})
