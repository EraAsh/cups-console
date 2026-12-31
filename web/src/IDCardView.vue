<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { api, ApiError, errorMessage } from './api'
import type { CapabilitiesResponse, IDCardLayout, IDCardSession, Job, LayoutInfo, Message, PrinterCapabilities } from './types'

const props = defineProps<{ printer: string; scanner: string }>()
const emit = defineEmits<{ printed: [job: Job] }>()
const sides = ['front', 'back'] as const
type Side = typeof sides[number]
const names = { front: '正面', back: '反面' }
const corners = ['左上', '右上', '右下', '左下']
const controls = [
  ['angle', '微调角度', -15, 15, 0.1], ['scale', '缩放', 0.8, 1.2, 0.01],
  ['brightness', '亮度', 0.5, 1.8, 0.01], ['contrast', '对比度', 0.5, 1.8, 0.01],
  ['sharpen', '锐化', 0, 2, 0.1],
] as const
const defaults = () => ({ rotate: 0, angle: 0, scale: 1, brightness: 1, contrast: 1, sharpen: 0, gray: false, crop: '' })
type Point = [number, number]
interface SideState {
  uploaded: boolean
  auto: boolean
  corners?: Point[]
  warnings?: Message[]
  adjust?: Partial<ReturnType<typeof defaults>>
}
function emptySide() {
  return {
    state: { uploaded: false, auto: false } as SideState,
    original: '', extension: '', preview: '', points: [] as Point[], adjust: defaults(),
  }
}
const cards = reactive({ front: emptySide(), back: emptySide() })
const session = ref('')
const busy = ref('')
const error = ref('')
const notice = ref('')
const scan = reactive({ resolution: 300, mode: 'color' })
const caps = ref<PrinterCapabilities>({})
const capsError = ref('')
const color = ref('monochrome')
const layout = reactive<IDCardLayout>({
  paper: '', orientation: 'portrait', arrangement: 'same-page-vertical', copies_per_page: 1,
  card_scale: 'actual', card_scale_percent: 100, gap_mm: 4, margin_mm: 10, offset_x_mm: 0,
  offset_y_mm: 0, border: false, rounded: false, crop_marks: false, labels: false,
})
const mark = reactive({ text: '', position: 'center', angle: 45, opacity: 0.15, font_size: 48 })
const preview = ref('')
const loaded = ref(false)
const info = ref<LayoutInfo>({})
let revision = 0
let disposed = false
const url = (path: string) => `/api/v1${session.value}/${path}?v=${++revision}`
function invalidate() {
  preview.value = ''
  loaded.value = false
  info.value = {}
}
watch(() => props.printer, async (printer, _, onCleanup) => {
  caps.value = {}
  capsError.value = ''
  layout.paper = ''
  color.value = 'monochrome'
  if (!printer) return
  let stale = false
  onCleanup(() => { stale = true })
  try {
    const result = await api<CapabilitiesResponse>(`/printers/${encodeURIComponent(printer)}/capabilities`)
    if (!stale) caps.value = result.capabilities
  } catch (e) {
    if (!stale) capsError.value = errorMessage(e)
  }
}, { immediate: true })
watch([layout, mark, color, () => props.printer, cards], invalidate, { deep: true, flush: 'sync' })

function dirty(side: Side) {
  const card = cards[side]
  return JSON.stringify(card.points) !== JSON.stringify(card.state.corners ?? []) ||
    JSON.stringify(card.adjust) !== JSON.stringify({ ...defaults(), ...card.state.adjust })
}
const missing = computed(() => {
  if (!props.printer) return '请先选择打印机'
  for (const side of sides) {
    if (layout.arrangement === (side === 'front' ? 'back-only' : 'front-only')) continue
    if (!cards[side].state.uploaded) return `请添加${names[side]}图片`
    if (dirty(side)) return `请先应用或重置${names[side]}的修改`
  }
  return ''
})
function clear() {
  for (const side of sides) {
    if (cards[side].original) URL.revokeObjectURL(cards[side].original)
    cards[side] = emptySide()
  }
  session.value = ''
  mark.text = ''
  invalidate()
}
onBeforeUnmount(() => { disposed = true; clear() })
async function run(label: string, action: () => Promise<void>) {
  if (busy.value) return
  busy.value = label
  error.value = notice.value = ''
  invalidate()
  try { await action() } catch (e) {
    error.value = errorMessage(e)
    if (e instanceof ApiError && e.status === 404 && e.message.includes('证件会话')) clear()
  } finally { busy.value = '' }
}
function removeSession() {
  return run('正在清除证件', async () => {
    await api(session.value, { method: 'DELETE' })
    clear()
  })
}
type Action = 'image' | 'scan' | 'detect' | 'corners' | 'adjust' | 'reset'
function update(side: Side, action: Action, file?: File) {
  return run(`正在处理${names[side]}`, async () => {
    const card = cards[side]
    let body: FormData | Record<string, unknown> | undefined
    if (file) {
      if (!/\.(jpe?g|png|webp)$/i.test(file.name) || !file.size || file.size > 10 * 1024 * 1024) {
        throw new Error('请选择不超过 10 MB 的 JPG、PNG 或 WebP 图片')
      }
      body = new FormData()
      body.append('file', file)
    } else if (action === 'scan') body = { scanner: props.scanner, ...scan }
    else if (action === 'corners') body = { points: card.points }
    else if (action === 'adjust') body = { ...card.adjust }
    if (!session.value) {
      const result = await api<{session: IDCardSession}>('/idcards', { method: 'POST' })
      session.value = `/idcards/${encodeURIComponent(result.session.id)}`
    }
    if (disposed) return
    // The server resolves *.orig.* by first match. A second extension could select an older identity.
    if (file || action === 'scan') {
      const extension = file ? file.name.split('.').pop()!.toLowerCase() : 'png'
      if (card.extension && card.extension !== extension) throw new Error('请先清除证件后再更换格式，避免误用旧图')
      card.extension = extension
    }
    const { state } = await api<{state: SideState}>(`${session.value}/${side}/${action}`, {
      method: 'POST', body, timeoutMs: action === 'scan' ? 300000 : 135000,
    })
    if (disposed) return
    if (file || action === 'scan') {
      if (card.original) URL.revokeObjectURL(card.original)
      card.original = file ? URL.createObjectURL(file) : ''
    }
    card.state = state
    card.adjust = { ...defaults(), ...state.adjust }
    card.points = state.corners?.map(([x,y]) => [x,y]) ?? []
    card.preview = url(`${side}/preview`)
  })
}
function upload(side: Side, event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) void update(side, 'image', file)
}
function pick(side: Side, event: MouseEvent) {
  const img = event.currentTarget as HTMLImageElement
  const rect = img.getBoundingClientRect()
  const points = cards[side].points
  if (busy.value || !img.naturalWidth || points.length >= 4) return
  points.push([Math.round((event.clientX - rect.left) * img.naturalWidth / rect.width),
    Math.round((event.clientY - rect.top) * img.naturalHeight / rect.height)])
}
function valid(points: Point[]) {
  return points.length === 4 && points.every(([x,y],i) => {
    const [a,b] = points[(i+1)%4], [c,d] = points[(i+2)%4]
    return Number.isFinite(x) && Number.isFinite(y) && x >= 0 && y >= 0 && x <= 20000 && y <= 20000 &&
      (a-x)*(d-b) > (b-y)*(c-a)
  })
}
function payload() {
  return { printer: props.printer, layout: { ...layout,
    watermark: mark.text.trim() ? { ...mark, text: mark.text.trim() } : undefined } }
}
function render() {
  if (missing.value) return
  return run('正在生成排版预览', async () => {
    const body = payload()
    const response = await api<{layout: LayoutInfo}>(`${session.value}/layout`, { method:'POST', body, timeoutMs:135000 })
    if (disposed || JSON.stringify(body) !== JSON.stringify(payload())) return
    info.value = response.layout ?? {}
    preview.value = url('layout-preview')
  })
}
function printCard() {
  if (missing.value || !loaded.value || !preview.value) return
  return run('正在提交证件打印', async () => {
    try {
      const { job } = await api<{job: Job}>(`${session.value}/print`, {
        method:'POST', body:{ ...payload(), color: color.value }, timeoutMs:180000,
      })
      if (!job?.id || job.status === 'failed') throw new Error('未确认提交，请检查任务列表')
      clear()
      notice.value = '证件打印任务已提交'
      emit('printed', job)
    } catch (e) {
      if (e instanceof ApiError && e.status === 502) clear()
      throw e
    }
  })
}
</script>

<template>
  <div class="id-workflow" :aria-busy="!!busy">
    <fieldset :disabled="!!busy">
      <div class="row">
        <span>JPG、PNG 或 WebP，每面不超过 10 MB。证件会话有效期 2 小时。</span>
        <button v-if="session" type="button" class="secondary" @click="removeSession">清除证件</button>
      </div>
      <div v-if="scanner" class="row">
        <label>扫描模式<select v-model="scan.mode"><option value="color">彩色</option><option value="gray">灰度</option><option value="bw">黑白</option></select></label>
        <label>分辨率<select v-model="scan.resolution"><option v-for="dpi in [150, 300, 600]" :key="dpi" :value="dpi">{{ dpi }} dpi</option></select></label>
      </div>
      <p v-else>选择扫描仪后可从平板扫描录入。</p>
      <div class="grid two">
        <div v-for="side in sides" :key="side" :data-side="side" class="panel form-panel">
          <h3>{{ names[side] }}（{{ side === 'front' ? '人像面' : '国徽面' }}）</h3>
          <div class="row">
            <label class="secondary picker">上传图片<input type="file" :aria-label="`上传${names[side]}`" accept="image/jpeg,image/png,image/webp" @change="upload(side,$event)"></label>
            <label class="secondary picker">拍照<input type="file" :aria-label="`拍摄${names[side]}`" capture="environment" accept="image/*" @change="upload(side,$event)"></label>
            <button type="button" class="secondary" data-action="scan" :disabled="!scanner" @click="update(side,'scan')">扫描{{ names[side] }}</button>
          </div>
          <template v-if="cards[side].state.uploaded">
            <img class="result" :src="cards[side].preview" :alt="`${names[side]}处理结果`">
            <p v-for="warning in cards[side].state.warnings" :key="warning.code" class="warn">{{ warning.message }}</p>
            <div class="row">
              <span>{{ cards[side].state.auto ? '已自动识别' : cards[side].state.corners?.length ? '已手动校正' : '未识别，请手动标记四角' }}</span>
              <button type="button" class="secondary" data-action="detect" @click="update(side,'detect')">重新识别</button>
            </div>
            <details>
              <summary>手动标记四角</summary>
              <p>原图像素坐标，按左上、右上、右下、左下顺序填写。重新校正会重置图像调节。</p>
              <template v-if="cards[side].original || !cards[side].state.corners?.length">
                <p>清空后可直接在原图上依次点选四角。</p>
                <img class="original" :src="cards[side].original || cards[side].preview" :alt="`${names[side]}原图`" @click="pick(side,$event)">
              </template>
              <div class="row">
                <button type="button" class="secondary" @click="cards[side].points = []">清空角点</button>
                <button type="button" class="secondary" :disabled="!cards[side].points.length" @click="cards[side].points.pop()">撤销一点</button>
                <button type="button" class="secondary" :disabled="cards[side].points.length >= 4" @click="cards[side].points.push([0,0])">添加坐标</button>
              </div>
              <div v-for="(point, i) in cards[side].points" :key="i" class="point">
                <span>{{ corners[i] }}</span>
                <input v-for="(axis, j) in ['X','Y']" :key="axis" v-model.number="point[j]" type="number" min="0" max="20000" step="any" :aria-label="`${names[side]}${corners[i]} ${axis}`">
              </div>
              <button type="button" class="secondary" data-action="corners" :disabled="!valid(cards[side].points)" @click="update(side,'corners')">应用四角校正</button>
            </details>
            <details v-if="cards[side].state.corners?.length === 4">
              <summary>图像调节</summary>
              <label>旋转<select name="rotate" v-model.number="cards[side].adjust.rotate"><option v-for="deg in [0,90,180,270]" :key="deg" :value="deg">{{ deg }}°</option></select></label>
              <label v-for="[key,title,min,max,step] in controls" :key="key">{{ title }}：{{ cards[side].adjust[key] }}
                <input type="range" v-model.number="cards[side].adjust[key]" :min="min" :max="max" :step="step">
              </label>
              <label>裁剪比例（左,上,右,下，各 0 到 1）<input v-model.trim="cards[side].adjust.crop" placeholder="0,0,1,1"></label>
              <label class="tick"><input type="checkbox" v-model="cards[side].adjust.gray">灰度</label>
              <button type="button" class="secondary" data-action="adjust" @click="update(side,'adjust')">应用调节</button>
            </details>
            <button type="button" class="link" data-action="reset" @click="update(side,'reset')">重置调节与未保存修改</button>
          </template>
        </div>
      </div>
      <div class="grid two">
        <div class="panel form-panel">
          <h3>证件排版</h3>
          <p v-if="capsError" class="warn">读取打印能力失败：{{ capsError }}</p>
          <div class="fields">
            <label>排列方式<select v-model="layout.arrangement" name="arrangement">
              <option value="same-page-vertical">同页上下</option><option value="same-page-horizontal">同页左右</option>
              <option value="separate">正反面分两页</option><option value="front-only">仅正面</option><option value="back-only">仅反面</option>
            </select></label>
            <label>每页组数<input type="number" min="1" max="6" v-model.number="layout.copies_per_page"></label>
            <label>纸张<select v-model="layout.paper"><option value="">打印机默认</option><option v-for="p in caps.paper_sizes" :key="p.raw_name || p.name" :value="p.raw_name || p.name">{{ p.name }}</option></select></label>
            <label>方向<select v-model="layout.orientation"><option value="portrait">纵向</option><option value="landscape">横向</option></select></label>
            <label>证件尺寸<select v-model="layout.card_scale"><option value="actual">实际大小</option><option value="110">110%</option><option value="120">120%</option><option value="fit">适应纸张</option><option value="custom">自定义</option></select></label>
            <label v-if="layout.card_scale === 'custom'">比例（%）<input type="number" min="50" max="200" v-model.number="layout.card_scale_percent"></label>
            <label>打印颜色<select v-model="color"><option value="monochrome">黑白</option><option v-if="caps.color_supported" value="color">彩色</option></select></label>
            <label>间隔（mm）<input type="number" min="0.1" max="50" step="0.1" v-model.number="layout.gap_mm"></label>
            <label>边距（mm）<input type="number" min="0" max="40" step="0.1" v-model.number="layout.margin_mm"></label>
            <label>水平偏移（mm）<input type="number" min="-20" max="20" step="0.1" v-model.number="layout.offset_x_mm"></label>
            <label>垂直偏移（mm）<input type="number" min="-20" max="20" step="0.1" v-model.number="layout.offset_y_mm"></label>
          </div>
          <div class="row">
            <label class="tick"><input type="checkbox" v-model="layout.border">边框</label>
            <label class="tick"><input type="checkbox" v-model="layout.rounded">圆角</label>
            <label class="tick"><input type="checkbox" v-model="layout.crop_marks">裁切线</label>
            <label class="tick"><input type="checkbox" v-model="layout.labels">正反面标签</label>
          </div>
          <label>打印水印（选填）<input name="watermark" v-model="mark.text" maxlength="40" placeholder="例如：仅限办理指定业务" autocomplete="off"></label>
          <div v-if="mark.text.trim()" class="fields">
            <label>位置<select v-model="mark.position"><option value="center">居中</option><option value="outside">证件下方</option><option value="top-left">左上</option><option value="top-right">右上</option><option value="bottom-left">左下</option><option value="bottom-right">右下</option></select></label>
            <label>字号<input type="number" min="8" max="96" v-model.number="mark.font_size"></label>
            <label>角度<input type="number" min="-90" max="90" v-model.number="mark.angle"></label>
            <label>不透明度<input type="number" min="0.05" max="0.6" step="0.01" v-model.number="mark.opacity"></label>
          </div>
        </div>
        <div class="panel form-panel">
          <h3>打印预览</h3>
          <p v-if="missing">{{ missing }}</p>
          <p v-else>{{ printer }}，单面打印 1 份。请核对排版与水印后再提交。</p>
          <button type="button" class="secondary" data-action="layout" :disabled="!!missing || !!busy" @click="render">生成排版预览</button>
          <template v-if="preview">
            <img :key="preview" :src="preview" alt="排版预览" @load="loaded = true" @error="invalidate(); error = '预览加载失败，请重新生成'">
            <p v-if="info.pages">共 {{ info.pages }} 页{{ info.pages > 1 ? '，仅预览第一页' : '' }}</p>
            <p v-if="info.card_w_mm">证件尺寸 {{ info.card_w_mm }} × {{ info.card_h_mm }} mm</p>
          </template>
          <button class="primary" type="button" data-action="print" :disabled="!!missing || !!busy || !loaded || !preview" @click="printCard">提交证件打印</button>
        </div>
      </div>
    </fieldset>
    <p v-if="error" role="alert" class="warn">{{ error }}</p>
    <p v-if="busy || notice" role="status">{{ busy || notice }}</p>
  </div>
</template>

<style scoped>
.id-workflow, fieldset, .panel, label, input, select { min-width:0; overflow-wrap:anywhere }
fieldset { padding:0; border:0; margin:0; display:grid; gap:16px }
.row, .tick { display:flex; flex-wrap:wrap; align-items:center; gap:10px }
.row { margin:8px 0 }
.panel { align-self:start }
.fields, .point { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:10px; margin:12px 0 }
.point { grid-template-columns:auto repeat(2,minmax(0,1fr)); align-items:center }
.picker { position:relative; overflow:hidden; margin:0; display:inline-flex; align-items:center }
.picker input { position:absolute; inset:0; opacity:0; cursor:pointer; width:100%; height:100% }
.picker:focus-within { outline:2px solid #a8f25e }
.tick input { width:auto; margin:0; accent-color:#a8f25e }
img { display:block; width:100%; height:auto; margin:12px auto }
.result { max-height:280px; object-fit:contain }
.original { cursor:crosshair }
details { margin:14px 0 }
summary { cursor:pointer; padding:8px 0 }
.primary { display:block; margin-top:16px }
.warn { color:#ffb47b }
[role] { position:sticky; bottom:12px; padding:12px; background:#202631; border-radius:9px }
@media(max-width:767px) { .grid.two { grid-template-columns:minmax(0,1fr) } }
@media(max-width:440px) { .fields { grid-template-columns:minmax(0,1fr) } }
</style>
