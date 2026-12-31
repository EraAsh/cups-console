import {mount,flushPromises} from '@vue/test-utils'
import {it,expect,vi,afterEach} from 'vitest'
import Sheets from './Sheets.vue'
afterEach(()=>vi.unstubAllGlobals())
const props={printer:'Demo',cap:{color_supported:false,paper_sizes:[{name:'A4',width_mm:210,height_mm:297}]}}
it('locks unsupported finishes, color and stale previews',async()=>{
 const fetcher=vi.fn(async()=>Response.json({file_id:'key',preview_url:'/preview'}));vi.stubGlobal('fetch',fetcher)
 const v=mount(Sheets,{props:{...props,photo:true}})
 for(const value of ['color','matte','glossy'])expect(v.get(`option[value=${value}]`).attributes('disabled')).toBeDefined()
 const input=v.get('input[type=file]');Object.defineProperty(input.element,'files',{value:[new File(['x'],'a.png')]});await input.trigger('change');await v.get('form').trigger('submit');await flushPromises();expect(fetcher.mock.calls.length).toBe(1);await v.get('img').trigger('load');expect(v.get('[data-print]').attributes('disabled')).toBeUndefined();await v.get('[name=scale]').setValue(85);expect(v.find('img').exists()).toBe(false);v.unmount()
})
it('keeps OCR off and reports invoice validation errors',async()=>{
 vi.stubGlobal('fetch',async()=>Response.json({error:'文件格式错误'},{status:415}));const v=mount(Sheets,{props:{...props,photo:false}});expect((v.get('[name=ocr]').element as HTMLInputElement).checked).toBe(false);const input=v.get('input[type=file]');Object.defineProperty(input.element,'files',{value:[new File(['x'],'a.pdf')]});await input.trigger('change');await v.get('form').trigger('submit');await flushPromises();expect(v.get('[role=alert]').text()).toContain('文件格式错误');v.unmount()
})
