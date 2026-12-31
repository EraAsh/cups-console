import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import IDCardView from './IDCardView.vue'

const base = '/api/v1/idcards'
const id = 'a'.repeat(32)
const session = `${base}/${id}`
const calls: {path:string; body:any; method:string}[] = []
const onPrinted = vi.fn()
function setup(rejectPrint = false) {
  vi.stubGlobal('fetch', async (path:string, init:RequestInit) => {
    const body = typeof init.body === 'string' ? JSON.parse(init.body) : init.body
    calls.push({path, body, method:init.method || 'GET'})
    if (path.endsWith('/capabilities')) return Response.json({capabilities:{color_supported:false}})
    if (path === base) return Response.json({session:{id}})
    if (path.endsWith('/layout')) return Response.json({layout:{pages:1}})
    if (path.endsWith('/print')) return rejectPrint ? Response.json({error:'设备离线'}, {status:502}) : Response.json({job:{id:'q',status:'queued'}}, {status:201})
    if (init.method === 'DELETE') return Response.json({deleted:id})
    return Response.json({state:{uploaded:true, auto:true, corners:body?.points || [[0,0],[80,0],[80,50],[0,50]], adjust:path.endsWith('/adjust') ? body : undefined}})
  })
  vi.stubGlobal('URL', class extends URL { static createObjectURL = () => 'blob:original'; static revokeObjectURL = vi.fn() })
  return mount(IDCardView, {props:{printer:'P',scanner:'S',onPrinted}})
}
afterEach(() => { onPrinted.mockClear(); calls.length = 0; vi.unstubAllGlobals() })

it('uses a single card session for upload, capture and scan, then prints only the reviewed layout', async () => {
  const view = setup()
  const print = () => view.get('[data-action="print"]')
  expect(print().attributes('disabled')).toBeDefined()
  const upload = view.get('[data-side="front"] input[type=file]:not([capture])')
  expect(view.get('[data-side="back"] input[capture]').attributes('capture')).toBe('environment')
  Object.defineProperty(upload.element,'files',{value:[new File(['photo'],'card.jpg',{type:'image/jpeg'})]})
  await upload.trigger('change'); await flushPromises()
  expect(calls.at(-1)?.path).toBe(`${session}/front/image`)
  expect(calls.at(-1)?.body.get('file').name).toBe('card.jpg')
  await view.get('[data-side="back"] [data-action="scan"]').trigger('click'); await flushPromises()
  expect(calls.at(-1)).toEqual({path:`${session}/back/scan`,method:'POST',body:{scanner:'S',resolution:300,mode:'color'}})
  const preview = async () => {
    await view.get('[data-action="layout"]').trigger('click'); await flushPromises()
    expect(calls.at(-1)?.path).toBe(`${session}/layout`)
    await view.get('img[alt="排版预览"]').trigger('load')
    expect(print().attributes('disabled')).toBeUndefined()
  }
  await preview()
  await view.get('input[name=watermark]').setValue('仅限办理业务')
  expect(print().attributes('disabled')).toBeDefined()
  await preview()
  const payload = calls.at(-1)?.body
  expect(payload.layout.watermark.text).toBe('仅限办理业务')
  await print().trigger('click'); await flushPromises()
  expect(calls.at(-1)).toEqual({path:`${session}/print`,method:'POST',body:{...payload,printer:'P',color:'monochrome'}})
  expect(view.find('[role=alert]').exists(), view.text()).toBe(false)
  expect(onPrinted).toHaveBeenCalledTimes(1)
  expect(onPrinted).toHaveBeenCalledWith({ id:'q', status:'queued' })
  expect(view.find('img').exists()).toBe(false)
  expect(calls.filter(c => c.path === base)).toHaveLength(1)
  expect(calls.every(c => c.path.startsWith(base) || c.path.endsWith('/capabilities'))).toBe(true)
  view.unmount()
})

it('posts original pixel points and explicit adjustments; never emits on print failure', async () => {
  const view = setup(true)
  async function click(action:string) {
    await view.get(`[data-action="${action}"]`).trigger('click'); await flushPromises()
  }
  await click('scan')
  const upload = view.get('[data-side=front] input[type=file]:not([capture])')
  Object.defineProperty(upload.element,'files',{value:[new File(['photo'],'other.jpg')]})
  await upload.trigger('change'); await flushPromises()
  expect(view.text()).toContain('清除证件后再更换格式')
  expect(calls.at(-1)?.path).toBe(`${session}/front/scan`)
  await click('detect')
  expect(calls.at(-1)?.path).toBe(`${session}/front/detect`)
  await view.get('input[aria-label="正面左上 X"]').setValue(3)
  await click('corners')
  expect(calls.at(-1)).toMatchObject({path:`${session}/front/corners`,body:{points:[[3,0],[80,0],[80,50],[0,50]]}})
  await view.get('select[name=rotate]').setValue('90'); await click('adjust')
  expect(calls.at(-1)).toMatchObject({path:`${session}/front/adjust`,body:{rotate:90}})
  await click('reset'); expect(calls.at(-1)?.path).toBe(`${session}/front/reset`)
  await view.get('select[name=arrangement]').setValue('front-only'); await click('layout')
  await view.get('img[alt="排版预览"]').trigger('load'); await click('print')
  expect(view.text()).toContain('设备离线'); expect(onPrinted).not.toHaveBeenCalled()
  view.unmount()
})
