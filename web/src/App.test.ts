import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import App from './App.vue'

afterEach(() => vi.unstubAllGlobals())

it('creates, edits, applies and deletes flat print presets; returns to login on expiry', async () => {
  let expired = false
  const presets: {name:string; options: Record<string, unknown>}[] = []
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    const path = url.replace('/api/v1', '')
    if (expired) return Response.json({}, {status:401})
    if (path.startsWith('/presets/') && init?.method === 'PUT') {
      const name = decodeURIComponent(path.slice('/presets/'.length))
      const options = JSON.parse(String(init.body))
      expect(options).not.toHaveProperty('options')
      presets.splice(0,presets.length,{name,options})
    }
    if (path.startsWith('/presets/') && init?.method === 'DELETE') presets.length=0
    return Response.json(path === '/presets' ? {presets} : path === '/devices' ? {devices:[{name:'Test'}]} : path.endsWith('/capabilities') ? {capabilities:{effective_max_copies:3,paper_sizes:[{name:'A4'}]}} : {})
  })
  vi.stubGlobal('fetch', fetcher)
  const w=mount(App)
  try {
    const button=(text:string)=>w.findAll('button').find(b=>b.text().trim().includes(text))!
    await flushPromises()
    await button('普通打印').trigger('click')
    const labelled=(name:string)=>w.findAll('label').find(l=>l.text().startsWith(name))!
    await labelled('方向').get('select').setValue('landscape')
    await labelled('水印文字').get('input').setValue('TEST')
    await button('自定义边距').trigger('click')
    await labelled('上边距').get('input').setValue('7')
    await button('预设').trigger('click')
    await labelled('预设名称').get('input').setValue('Sample')
    await button('保存当前参数').trigger('click'); await flushPromises()
    expect(presets[0].options).toMatchObject({orientation:'landscape',scale:'fit',paper:'A4',margins:{top:7},watermark:{text:'TEST'}})
    await button('编辑').trigger('click')
    await labelled('缩放').get('select').setValue('actual')
    await w.get('nav').findAll('button').find(b=>b.text().includes('预设'))!.trigger('click')
    await button('保存当前参数').trigger('click'); await flushPromises()
    expect(presets[0].options.scale).toBe('actual')
    await button('使用').trigger('click')
    expect((labelled('上边距').get('input').element as HTMLInputElement).value).toBe('7')
    await w.get('nav').findAll('button').find(b=>b.text().includes('预设'))!.trigger('click')
    await button('删除').trigger('click'); await flushPromises()
    expect(presets).toEqual([])
    expired=true
    await w.get('.icon-btn').trigger('click'); await flushPromises()
    expect(w.find('input[type=password]').exists()).toBe(true)
  } finally {w.unmount()}
})

it('shows connection progress, localized tasks and validates preset names', async()=>{
 history.replaceState(null,'','/')
 let finish!:()=>void
 const ready=new Promise<void>(resolve=>finish=resolve)
 vi.stubGlobal('fetch',async(url:string)=>{
   if(url.endsWith('/devices'))await ready
   return Response.json(url.endsWith('/session')?{password_change_required:true}:url.endsWith('/print-jobs')?{jobs:Array.from({length:11},(_,i)=>({id:String(i),filename:`文档${i}`,kind:'copy',status:'completed'}))}:{})
 })
 const wrapper=mount(App)
 try{
   await flushPromises();expect(wrapper.text()).toContain('正在连接设备');expect(wrapper.find('.stats').exists()).toBe(false)
   finish();await flushPromises();expect(wrapper.text()).toContain('初始密码')
   const go=(s:string)=>wrapper.findAll('nav button').find(b=>b.text().includes(s))!.trigger('click')
   await go('任务');expect(wrapper.get('.table').text()).toContain('已完成');expect(wrapper.findAll('.tr:not(.th)')).toHaveLength(10)
   await wrapper.get('input[type=search]').setValue('文档10');expect(wrapper.findAll('.tr:not(.th)')).toHaveLength(1)
   await go('预设');await wrapper.get('.preset-editor input').setValue('   ');expect(wrapper.get('.preset-editor button').attributes('disabled')).toBeDefined()
 }finally{wrapper.unmount();history.replaceState(null,'','/')}
})
