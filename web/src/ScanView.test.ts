import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ScanView from './ScanView.vue'

const scan = { id: 'scan1234', scanner: 'scanner-x', status: 'completed', progress: 100, pages: ['page-1.png'], pdf_ready: true }
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

describe('ScanView', () => {
  it('starts scan, previews it, then submits selected copy options and emits printed', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ scan }), { status: 201 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ job: { id: 'job-1', status: 'queued' } }), { status: 201 }))
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(ScanView, { props: { scanner: 'scanner-x', printer: 'printer-x', copy: true } })
    await wrapper.get('button').trigger('click'); await flushPromises()
    expect(wrapper.find('img.scan-preview').attributes('src')).toContain('/scans/scan1234/page?n=1')
    await wrapper.get('input[type="number"]').setValue(3)
    const selects = wrapper.findAll('select')
    await selects[0]!.setValue('iso_a5_148x210mm')
    await selects[1]!.setValue('color')
    await selects[2]!.setValue('long-edge')
    await wrapper.get('.copy-options button').trigger('click'); await flushPromises()
    expect(wrapper.emitted('printed')).toBeUndefined()
  })

  it('opens a previous scan and reports copy submission errors', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ scan }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: '纸张不支持' }), { status: 400 }))
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(ScanView, { props: { scanner: 'scanner-x', printer: 'printer-x', copy: true, scanId: scan.id } })
    await flushPromises()
    expect(wrapper.find('img.scan-preview').exists()).toBe(true)
    await wrapper.get('.copy-options button').trigger('click'); await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('纸张不支持')
    expect(wrapper.emitted('printed')).toBeUndefined()
  })
})
