import {mount,flushPromises} from '@vue/test-utils'
import {it,expect,vi,afterEach} from 'vitest'
import App from './App.vue'
afterEach(()=>vi.unstubAllGlobals())
it('previews the selected Calc area and invalidates the conversion on editing',async()=>{
 history.replaceState(null,'','/print')
 let payload:FormData|undefined
 vi.stubGlobal('fetch',async(url:string,init:RequestInit)=>{
 if(url.endsWith('/files')){payload=init.body as FormData;return Response.json({id:'draft'})}
 if(url.endsWith('/preview/info'))return Response.json({preview:{pages:1}})
 return Response.json({})})
 const v=mount(App);try{await flushPromises();const f=v.get('.drop input');expect(f.attributes('accept')).toContain('.pptx');Object.defineProperty(f.element,'files',{value:[new File(['x'],'book.xls')]});await f.trigger('change');await v.get('[name=area]').setValue('A1:B3');await v.get('[name=direction]').setValue('landscape');await v.get('[name=fit]').setValue(true);await v.findAll('button').find(b=>b.text()==='生成预览')!.trigger('click');await flushPromises();expect(payload?.get('area')).toBe('A1:B3');expect(payload?.get('fit')).toBe('true');expect(payload?.get('direction')).toBe('landscape');expect(v.find('.preview img').exists()).toBe(true);await v.get('[name=area]').setValue('A2:B4');expect(v.find('.preview img').exists()).toBe(false)}finally{v.unmount();history.replaceState(null,'','/')}
})
it('shows a conversion timeout without submitting a print job',async()=>{
 history.replaceState(null,'','/print');let jobs=0
 vi.stubGlobal('fetch',async(url:string,init:RequestInit)=>{if(url.endsWith('/print-jobs')&&init.method==='POST')jobs++;return url.endsWith('/files')?Response.json({error:'文档转换超时'},{status:504}):Response.json({})})
 const v=mount(App);try{await flushPromises();const f=v.get('.drop input');Object.defineProperty(f.element,'files',{value:[new File(['x'],'report.docx')]});await f.trigger('change');await v.findAll('button').find(b=>b.text()==='生成预览')!.trigger('click');await flushPromises();expect(v.text()).toContain('文档转换超时');expect(jobs).toBe(0)}finally{v.unmount();history.replaceState(null,'','/')}
})
