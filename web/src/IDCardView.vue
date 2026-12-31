<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { api, ApiError, errorMessage } from './api'
import type { CapabilitiesResponse, IDCardLayout, IDCardSession, Job, LayoutInfo, Message, PrinterCapabilities, ScannerDevice } from './types'

const props = defineProps<{ printer: string; scanner: string }>()
const emit = defineEmits<{ printed: [job: Job] }>()
const sides = ['front', 'back'] as const
type Side = typeof sides[number]
const names = { front: '正面', back: '反面' }
const corners = ['左上', '右上', '右下', '左下']
const scanModes = [{ value: 'color', label: '彩色' }, { value: 'gray', label: '灰度' }, { value: 'bw', label: '黑白' }] as const
type ScanMode = typeof scanModes[number]['value']
const scanAliases: Record<ScanMode, string[]> = {
  color: ['color', 'rgb24'], gray: ['gray', 'grayscale', 'grayscale8'], bw: ['bw', 'lineart', 'binary', 'blackandwhite1'],
}
const defaultResolutions = [150, 300, 600]
const imageTypes = 'image/jpeg,image/png,image/webp'
const sources = { upload: '已上传', camera: '已拍摄', scan: '已扫描' }
type ImageSource = keyof typeof sources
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
    original: '', extension: '', preview: '', points: [] as Point[], adjust: defaults(), source: '' as ImageSource | '',
    previewFailed: false,
  }
}
const cards = reactive({ front: emptySide(), back: emptySide() })
const session = ref('')
const busy = ref('')
const error = ref('')
const notice = ref('')
const scan = reactive<{ resolution: number; mode: ScanMode | '' }>({ resolution: 300, mode: 'color' })
const scannerDevice = ref<ScannerDevice>()
const scannerLoading = ref(false)
const scannerCapsUnavailable = ref(false)
const cameraInputs: Partial<Record<Side, HTMLInputElement>> = {}
const scannerModes = computed(() => {
  const reported = scannerDevice.value?.capabilities?.color_modes?.map(mode => mode.trim().toLowerCase())
  return scanModes.filter(({ value }) => !reported?.length || scanAliases[value].some(alias => reported.includes(alias)))
})
const scannerResolutions = computed(() => {
  const reported = scannerDevice.value?.capabilities?.resolutions
  return reported?.length ? [...new Set(reported.filter(dpi => dpi >= 75 && dpi <= 1200))] : defaultResolutions
})
const resolutionOptions = computed(() => [...new Set([...defaultResolutions, ...scannerResolutions.value])].sort((a, b) => a - b))
const scanBlocked = computed(() => {
  if (!props.scanner) return '选择扫描仪后可从平板扫描录入。'
  if (scannerLoading.value) return '正在读取扫描仪能力。'
  if (scannerDevice.value?.online === false) return '扫描仪离线。'
  if (scannerDevice.value?.capabilities?.flatbed === false) return '此扫描仪不支持平板扫描。'
  if (!scannerModes.value.length || !scannerResolutions.value.length) return '此扫描仪没有可用的证件扫描选项。'
  return ''
})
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
watch(() => props.scanner, async (scanner, _, onCleanup) => {
  scannerDevice.value = undefined
  scannerCapsUnavailable.value = false
  scannerLoading.value = !!scanner
  scan.mode = 'color'
  scan.resolution = 300
  if (!scanner) return
  let stale = false
  onCleanup(() => { stale = true })
  try {
    const { scanner: device } = await api<{ scanner: ScannerDevice }>(`/scanners/${encodeURIComponent(scanner)}/capabilities`)
    if (stale) return
    scannerDevice.value = device
    scan.mode = scannerModes.value[0]?.value ?? ''
    scan.resolution = scannerResolutions.value.includes(300) ? 300 : (scannerResolutions.value[0] ?? 0)
  } catch {
    if (!stale) scannerCapsUnavailable.value = true
  } finally {
    if (!stale) scannerLoading.value = false
  }
}, { immediate: true })
watch([layout, mark, color, () => props.printer, cards], invalidate, { deep: true, flush: 'sync' })

function cornersDirty(side: Side) {
  const card = cards[side]
  return JSON.stringify(card.points) !== JSON.stringify(card.state.corners ?? [])
}
function adjustmentDirty(side: Side) {
  const card = cards[side]
  return JSON.stringify(card.adjust) !== JSON.stringify({ ...defaults(), ...card.state.adjust })
}
const missing = computed(() => {
  if (!props.printer) return '请先选择打印机'
  for (const side of sides) {
    if (layout.arrangement === (side === 'front' ? 'back-only' : 'front-only')) continue
    if (!cards[side].state.uploaded) return `请添加${names[side]}图片`
    if (cornersDirty(side) || adjustmentDirty(side)) return `请先应用或重置${names[side]}的修改`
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
  if (!session.value) return
  return run('正在清除证件', async () => {
    await api(session.value, { method: 'DELETE' })
    clear()
  })
}
type Action = 'image' | 'scan' | 'detect' | 'corners' | 'adjust' | 'reset'
function update(side: Side, action: Action, file?: File, source: ImageSource = 'upload') {
  if (action === 'scan' && (scanBlocked.value || !scannerModes.value.some(({ value }) => value === scan.mode) || !scannerResolutions.value.includes(scan.resolution))) return
  return run(source === 'camera' ? `正在处理${names[side]}照片` : `正在处理${names[side]}`, async () => {
    const card = cards[side]
    let body: FormData | Record<string, unknown> | undefined
    if (file) {
      if (!/\.(jpe?g|png|webp)$/i.test(file.name) || !file.size || file.size > 10 * 1024 * 1024) {
        throw new Error('请选择不超过 10 兆字节的图片（.jpg、.jpeg、.png 或 .webp）')
      }
      body = new FormData()
      body.append('file', file)
    } else if (action === 'scan') body = { scanner: props.scanner, mode: scan.mode, resolution: scan.resolution }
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
      card.source = action === 'scan' ? 'scan' : source
    }
    card.state = state
    card.adjust = { ...defaults(), ...state.adjust }
    card.points = state.corners?.map(([x,y]) => [x,y]) ?? []
    card.preview = url(`${side}/preview`)
    card.previewFailed = false
  })
}
function upload(side: Side, event: Event, source: ImageSource = 'upload') {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) void update(side, 'image', file, source)
}
function setCameraInput(side: Side, element: unknown) {
  cameraInputs[side] = element instanceof HTMLInputElement ? element : undefined
}
function pick(side: Side, event: MouseEvent) {
  const img = event.currentTarget as HTMLImageElement
  const rect = img.getBoundingClientRect()
  const points = cards[side].points
  if (busy.value || !img.naturalWidth || !img.naturalHeight || !rect.width || !rect.height || points.length >= 4) return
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
        <span>每面不超过 10 兆字节（.jpg、.jpeg、.png 或 .webp）。证件会话有效期 2 小时。</span>
        <button type="button" class="secondary" data-action="clear" :disabled="!session || !!busy" @click="removeSession">清除证件</button>
      </div>
      <div v-if="scanner" class="row">
        <label>扫描模式<select v-model="scan.mode" name="scan-mode" :disabled="!!scanBlocked">
          <option v-for="mode in scanModes" :key="mode.value" :value="mode.value" :disabled="!scannerModes.includes(mode)">{{ mode.label }}</option>
        </select></label>
        <label>分辨率（每英寸点数）<select v-model="scan.resolution" name="scan-resolution" :disabled="!!scanBlocked">
          <option v-for="dpi in resolutionOptions" :key="dpi" :value="dpi" :disabled="!scannerResolutions.includes(dpi)">{{ dpi }}</option>
        </select></label>
      </div>
      <p v-if="scanBlocked">{{ scanBlocked }}</p>
      <p v-else-if="scannerCapsUnavailable">未能读取扫描仪能力，所列选项尚未确认是否受支持。</p>
      <div class="grid two">
        <div v-for="side in sides" :key="side" :data-side="side" class="panel form-panel">
          <h3>{{ names[side] }}（{{ side === 'front' ? '人像面' : '国徽面' }}）</h3>
          <div class="row">
            <label class="secondary picker">上传图片<input type="file" :aria-label="`上传${names[side]}`" :accept="imageTypes" @change="upload(side,$event)"></label>
            <button type="button" class="secondary" data-action="camera" @click="cameraInputs[side]?.click()">{{ cards[side].source === 'camera' ? '重新拍照' : '拍照' }}（{{ names[side] }}）</button>
            <input :ref="el => setCameraInput(side, el)" hidden type="file" capture="environment" accept="image/*" @change="upload(side,$event,'camera')">
            <button type="button" class="secondary" data-action="scan" :disabled="!!scanBlocked" @click="update(side,'scan')">扫描{{ names[side] }}</button>
          </div>
          <p v-if="!cards[side].state.uploaded">尚未录入。拍照时请让证件四角完整入镜，并避开反光。</p>
          <template v-if="cards[side].state.uploaded">
            <h4>图像核对</h4>
            <p v-if="cards[side].source" aria-live="polite">{{ sources[cards[side].source] }}，请核对方向、边缘和文字清晰度。</p>
            <img v-if="!cards[side].previewFailed" :key="cards[side].preview" class="result" :src="cards[side].preview" :alt="`${names[side]}处理预览`" @error="cards[side].previewFailed = true">
            <p v-else class="warn">图像预览加载失败，请重新识别或录入图片。</p>
            <p v-for="warning in cards[side].state.warnings" :key="warning.code" class="warn">{{ warning.message }}</p>
            <div class="row">
              <span>{{ cards[side].state.auto ? '已自动识别' : cards[side].state.corners?.length ? '已手动校正' : '未识别，请手动标记四角' }}</span>
              <button type="button" class="secondary" data-action="detect" @click="update(side,'detect')">重新识别</button>
            </div>
            <p>如边缘不准确，请手动标记四角：左上 → 右上 → 右下 → 左下。应用校正后，请再次核对上方预览。</p>
            <details :open="!cards[side].state.corners?.length">
              <summary>手动标记四角</summary>
              <p>填写原图像素坐标。重新校正会重置图像调节。</p>
              <template v-if="cards[side].original || (!cards[side].state.corners?.length && !cards[side].previewFailed)">
                <p>清空角点后，也可以在下方原图上按顺序点选四角。</p>
                <img class="original" :src="cards[side].original || cards[side].preview" :alt="`${names[side]}原图（用于点选四角）`" @click="pick(side,$event)">
              </template>
              <p v-else>当前无法显示原图供点选；请填写原图坐标，或重新上传图片后点选。</p>
              <p aria-live="polite">已标记 {{ cards[side].points.length }} 个角点{{ cards[side].points.length < 4 ? `，下一角：${corners[cards[side].points.length]}` : '' }}。</p>
              <div class="row">
                <button type="button" class="secondary" @click="cards[side].points = []">清空角点</button>
                <button type="button" class="secondary" :disabled="!cards[side].points.length" @click="cards[side].points.pop()">撤销一点</button>
                <button type="button" class="secondary" :disabled="cards[side].points.length >= 4" @click="cards[side].points.push([0,0])">添加坐标</button>
              </div>
              <div v-for="(point, i) in cards[side].points" :key="i" class="point">
                <span>{{ corners[i] }}</span>
                <input v-for="(axis, j) in ['横坐标','纵坐标']" :key="axis" v-model.number="point[j]" type="number" min="0" max="20000" step="any" :aria-label="`${names[side]}${corners[i]}${axis}`">
              </div>
              <button type="button" class="secondary" data-action="corners" :disabled="!valid(cards[side].points)" @click="update(side,'corners')">应用四角校正</button>
            </details>
            <fieldset class="adjustments" :disabled="cards[side].state.corners?.length !== 4 || cornersDirty(side)">
              <legend>图像调节</legend>
              <p v-if="cards[side].state.corners?.length !== 4 || cornersDirty(side)">请先应用四角校正，再调节图像。</p>
              <p v-else-if="adjustmentDirty(side)" aria-live="polite">调节尚未应用，上方仍显示上一次的结果。</p>
              <p v-else>应用调节后，上方预览会更新。</p>
              <div class="fields">
                <label>旋转<select name="rotate" v-model.number="cards[side].adjust.rotate"><option v-for="deg in [0,90,180,270]" :key="deg" :value="deg">{{ deg }} 度</option></select></label>
                <label v-for="[key,title,min,max,step] in controls" :key="key">{{ title }}：{{ cards[side].adjust[key] }}
                  <input :name="key" type="range" v-model.number="cards[side].adjust[key]" :min="min" :max="max" :step="step">
                </label>
                <label>裁剪比例（左、上、右、下，用逗号分隔，各为 0 到 1）<input v-model.trim="cards[side].adjust.crop" placeholder="0,0,1,1"></label>
                <label class="tick"><input type="checkbox" v-model="cards[side].adjust.gray">转为灰度</label>
              </div>
              <button type="button" class="secondary" data-action="adjust" :disabled="!adjustmentDirty(side) || cards[side].state.corners?.length !== 4 || cornersDirty(side)" @click="update(side,'adjust')">应用调节</button>
            </fieldset>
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
            <label>打印颜色<select v-model="color"><option value="monochrome">黑白</option><option :disabled="caps.color_supported !== true" value="color">{{ caps.color_supported ? '彩色' : '彩色（不可用）' }}</option></select></label>
            <label>间隔（毫米）<input type="number" min="0.1" max="50" step="0.1" v-model.number="layout.gap_mm"></label>
            <label>边距（毫米）<input type="number" min="0" max="40" step="0.1" v-model.number="layout.margin_mm"></label>
            <label>水平偏移（毫米）<input type="number" min="-20" max="20" step="0.1" v-model.number="layout.offset_x_mm"></label>
            <label>垂直偏移（毫米）<input type="number" min="-20" max="20" step="0.1" v-model.number="layout.offset_y_mm"></label>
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
          <p v-else>{{ printer }}，单面打印 1 份。请核对排版与水印后再提交；修改设置后需重新生成预览。</p>
          <button type="button" class="secondary" data-action="layout" :disabled="!!missing || !!busy" @click="render">生成排版预览</button>
          <template v-if="preview">
            <img :key="preview" :src="preview" alt="排版预览" @load="loaded = true" @error="invalidate(); error = '预览加载失败，请重新生成'">
            <p v-if="info.pages">共 {{ info.pages }} 页{{ info.pages > 1 ? '，仅预览第一页' : '' }}</p>
            <p v-if="info.card_w_mm">证件尺寸 {{ info.card_w_mm }} × {{ info.card_h_mm }} 毫米</p>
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
.adjustments { display:block; margin:14px 0; padding:10px; border:1px solid #485366; border-radius:9px }
.adjustments input[type=range] { padding:0; accent-color:#a8f25e }
.primary { display:block; margin-top:16px }
.warn { color:#ffb47b }
[role] { position:sticky; bottom:12px; padding:12px; background:#202631; border-radius:9px }
@media(max-width:767px) { .grid.two { grid-template-columns:minmax(0,1fr) } }
@media(max-width:440px) { .fields { grid-template-columns:minmax(0,1fr) } }
</style>
