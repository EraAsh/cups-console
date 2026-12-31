<script setup lang="ts">
import {computed,reactive,ref,watch} from 'vue'
import {api,errorMessage} from './api'
import type {PrinterCapabilities} from './types'
const props=defineProps<{photo:boolean;printer:string;cap:(PrinterCapabilities & {borderless_supported?:boolean;accepting_jobs?:boolean})|null}>()
const emit=defineEmits(['printed'])
const files=ref<File[]>([]),busy=ref(false),error=ref(''),loaded=ref(false),page=ref(1)
const draft=ref<{file_id:string;preview_url:string;pages?:number;ocr_text?:string}>()
const settings=reactive({paper:'A4',n:1,rotate:0,fit:'fit',scale:100,margin:6,bleed:false,finish:'',color:'monochrome',width:102,height:152,crop:0,landscape:false,center:true,ocr:false})
const sizes:Record<string,number[]>={'3':[50.8,76.2],'4':[76.2,101.6],'5':[88.9,127],'6':[101.6,152.4],'7':[127,177.8],'8':[152.4,203.2],A4:[210,297],A5:[148,210]}
const supports=(re:RegExp)=>!!props.cap?.paper_types?.some(t=>re.test(t))
const supported=computed(()=>{
 const size=sizes[settings.paper]||[settings.width,settings.height]
 return props.cap?.paper_sizes?.some(p=>Math.abs((p.width_mm||0)-size[0])<=.15&&Math.abs((p.height_mm||0)-size[1])<=.15||settings.paper==='custom'&&/^custom(_min_|$)/i.test(p.raw_name||''))
})
let version=0
function reset(){version++;draft.value=undefined;loaded.value=false;page.value=1;error.value=''}
watch([settings,files,()=>props.printer],reset,{flush:'sync'})
watch(()=>settings.paper,()=>{if(!props.photo&&settings.paper==='A5')settings.n=1})
watch(()=>props.printer,()=>{settings.color='monochrome';settings.finish='';settings.bleed=false})
function pick(event:Event){const input=event.target as HTMLInputElement;files.value=[...files.value,...Array.from(input.files||[])];input.value=''}
async function prepare(){
 if(busy.value||!files.value.length)return
 reset();const current=version;busy.value=true
 const s=settings,m=s.margin,c=s.crop/100,form=new FormData()
 const options=props.photo?{paper:s.paper,n_up:s.n,custom_paper:s.paper==='custom'?{width:s.width,height:s.height,unit:'mm'}:undefined,rotate:s.rotate,fit:s.bleed?'fill':s.fit,scale_percent:s.scale,color:s.color,paper_type:s.finish,full_bleed:s.bleed,margins:s.bleed?undefined:{top:m,bottom:m,left:m,right:m,unit:'mm'},crop:c?{x:c,y:c,width:1-2*c,height:1-2*c}:undefined}:{paper:s.paper,n_up:s.n,margin:m,scale:s.scale,landscape:s.landscape,center:s.center,ocr:s.ocr}
 form.append('options',JSON.stringify(options));files.value.forEach(f=>form.append('file',f))
 try{const result=await api<NonNullable<typeof draft.value>>(props.photo?'/photos/prepare':'/invoices/prepare',{method:'POST',body:form,timeoutMs:35000});if(current===version)draft.value=result}
 catch(e){error.value=errorMessage(e)}finally{busy.value=false}
}
const ready=computed(()=>draft.value&&loaded.value&&!busy.value&&props.printer&&supported.value&&props.cap?.accepting_jobs!==false)
async function submit(){
 if(!ready.value||!draft.value||!window.confirm(`确认向 ${props.printer} 提交 ${draft.value.pages||1} 页，单面一份？`))return
 busy.value=true;const id=draft.value.file_id;reset()
 try{await api('/print-jobs',{method:'POST',body:{printer:props.printer,file_id:id,copies:1,duplex:'none',color:settings.color}});files.value=[];emit('printed')}
 catch(e){error.value=errorMessage(e)+'。请先核对任务列表，避免重复提交。'}finally{busy.value=false}
}
</script>
<template>
<div class="form-grid sheets">
<form class="panel" @submit.prevent="prepare"><fieldset :disabled="busy"><h3>{{photo?'照片与拼版':'发票与版面'}}</h3>
<div class="actions"><label class="secondary pick">{{photo?'选择照片':'选择发票'}}<input type="file" multiple :accept="photo?'.jpg,.jpeg,.png,.webp,.heic,.heif':'.pdf,.ofd,.jpg,.jpeg,.png,.webp'" @change="pick"></label><label class="secondary pick">拍照<input type="file" capture="environment" accept="image/*" @change="pick"></label><button type="button" class="link" :disabled="!files.length" @click="files=[]">清空</button></div>
<small>{{photo?'支持 JPG、PNG、WebP，每张最多 12 MB。单张可重复拼版。HEIC 请在相册中先导出为 JPG。':'按选择顺序排版，最多 10 页。支持 PDF、图片和简单图文 OFD。复杂 OFD 请用原阅读器导出 PDF。自动裁白边，请核对内容。'}}</small>
<ol><li v-for="(file,i) in files" :key="i">{{file.name}} <button type="button" class="link" @click="files=files.filter((_,k)=>k!==i)">移除</button></li></ol>
<div class="field-row"><label>纸张尺寸<select v-model="settings.paper"><option>A4</option><option>A5</option><template v-if="photo"><option v-for="n in [3,4,5,6,7,8]" :key="n" :value="String(n)">{{n}} 寸</option><option value="custom">自定义</option></template></select></label>
<label>每页张数<select v-model.number="settings.n"><option v-for="n in photo?[1,2,4,6,9]:settings.paper==='A4'?[1,2]:[1]" :key="n" :value="n">{{n}} 张</option></select></label></div>
<div class="field-row" v-if="settings.paper==='custom'"><label>宽（毫米）<input required type="number" min="50" max="1200" v-model.number="settings.width"></label><label>高（毫米）<input required type="number" min="50" max="1200" v-model.number="settings.height"></label></div>
<div v-if="photo" class="field-row"><label>照片适配<select v-model="settings.fit" :disabled="settings.bleed"><option value="fit">完整留白</option><option value="fill">填满裁切</option></select></label><label>顺时针旋转<select v-model.number="settings.rotate"><option v-for="n in [0,90,180,270]" :key="n" :value="n">{{n}}°</option></select></label>
<label>纸张类型<select v-model="settings.finish"><option value="">设备默认</option><option value="plain" :disabled="!supports(/^(plain|stationery)$/i)">普通纸</option><option value="glossy" :disabled="!supports(/^(photographic-glossy|glossy|gloss|photo-glossy|photoglossy)$/i)">光面照片纸</option><option value="matte" :disabled="!supports(/^(photographic-matte|matte|photo-matte|photomatte)$/i)">哑面照片纸</option></select></label>
<label>颜色<select v-model="settings.color"><option value="monochrome">黑白</option><option value="color" :disabled="!cap?.color_supported">彩色</option></select></label>
<label>四边各裁去 {{settings.crop}}%<input type="range" min="0" max="45" v-model.number="settings.crop"></label><label><input type="checkbox" :disabled="!cap?.borderless_supported" v-model="settings.bleed">无边距满版</label></div>
<div v-else class="field-row"><label>方向<select v-model="settings.landscape"><option :value="false">纵向</option><option :value="true">横向</option></select></label><label><input type="checkbox" v-model="settings.center">居中排列</label><label><input name="ocr" type="checkbox" v-model="settings.ocr">识别文字（仅本地）</label></div>
<div class="field-row"><label>缩放（%）<input name="scale" type="number" required :min="settings.bleed?100:10" :max="photo?400:100" v-model.number="settings.scale"></label><label>边距（毫米）<input type="number" required min="1" max="40" :disabled="settings.bleed" v-model.number="settings.margin"></label></div>
<small>灰色选项表示设备未报告支持。{{supported?'':'所选尺寸仅可预览，请更换纸张后再打印。'}}</small>
<button class="primary wide" :disabled="!files.length||busy">{{busy?'处理中…':'生成排版预览'}}</button></fieldset></form>
<section class="panel"><h3>打印预览</h3><p v-if="error" role="alert" class="alert">{{error}}</p><template v-if="draft"><img :key="page" :src="draft.preview_url+'?page='+page" alt="实际打印版面" @load="loaded=true" @error="loaded=false;error='预览失败，请重新生成'">
<div class="actions" v-if="(draft.pages||1)>1"><button class="secondary" :disabled="page===1" @click="loaded=false;page--">上一页</button>{{page}} / {{draft.pages}}<button class="secondary" :disabled="page===draft.pages" @click="loaded=false;page++">下一页</button></div>
<details v-if="settings.ocr"><summary>识别结果</summary><pre>{{draft.ocr_text||'未识别到文字'}}</pre></details></template>
<p v-else class="muted">选择文件并生成预览。修改参数后需要重新预览，确认后才会打印。</p>
<button class="primary wide" data-print :disabled="!ready" @click="submit">确认打印</button></section>
</div></template>
<style scoped>
.sheets{display:grid;gap:20px;align-items:start}.sheets fieldset{border:0;margin:0;padding:0;min-width:0}.pick{position:relative;overflow:hidden;margin:0}.pick input{position:absolute;inset:0;opacity:0;height:100%;margin:0;cursor:pointer}.actions{display:flex;gap:10px;align-items:center;flex-wrap:wrap;margin-bottom:14px}.sheets img{display:block;max-width:100%;max-height:64vh;margin:0 auto 16px;border:1px solid #879399}.sheets input[type=checkbox]{display:inline;width:auto;margin-right:6px}.sheets pre{white-space:pre-wrap;overflow:auto;max-height:200px}.sheets .wide{margin-top:14px}.sheets li{overflow-wrap:anywhere}.sheets label{align-self:center}
</style>
