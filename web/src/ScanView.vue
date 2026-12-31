<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { api, apiBlob, errorMessage } from './api'
import type { Job, Scan } from './types'

const props = withDefaults(defineProps<{ scanner: string; printer: string; copy: boolean; scanId?: string }>(), { scanId: '' })
const emit = defineEmits<{ printed: [job: Job] }>()

const statusLabels: Record<string, string> = {
  queued: '等待扫描', scanning: '正在扫描', processing: '正在处理',
  completed: '扫描完成', failed: '扫描失败', cancelled: '扫描已取消',
}
const safeMessages = new Map(Object.entries({
  '必须选择扫描仪': '请选择扫描仪',
  '扫描仪不存在或已离线': '扫描仪不存在或已离线，请检查连接',
  'source 只能是 flatbed 或 adf': '扫描来源只能选择平板或自动进纸器（ADF）',
  'mode 只能是 color、gray 或 bw': '扫描模式只能选择彩色、灰度或黑白',
  'resolution 必须在 75 到 1200 dpi 之间': '扫描分辨率必须在 75 到 1200 DPI 之间',
  'paper 只能是 a4、a5、idcard 或 custom': '扫描纸张规格无效，请重新选择',
  'paper=custom 时必须提供 region.width_mm 与 region.height_mm': '自定义纸张必须填写宽度和高度',
  'region 尺寸必须在 10–400 mm × 10–600 mm 之间': '纸张宽度须为 10–400 毫米，高度须为 10–600 毫米',
  'format 只能是 pdf、jpg 或 png': '扫描格式只能选择 PDF、JPG 或 PNG',
  'format 只能是 pdf、jpg、png 或 txt': '下载格式只能选择 PDF、JPG、PNG 或 TXT',
  'duplex 仅支持 ADF 来源': '只有自动进纸器（ADF）支持双面扫描',
  '扫描请求 JSON 格式错误或包含未知字段': '扫描设置无效，请检查后重试',
  '复印请求 JSON 格式错误或包含未知字段': '复印设置无效，请检查后重试',
  '扫描任务 ID 无效': '扫描任务无效',
  '扫描任务不存在或已清理': '扫描任务不存在或已过期，请重新扫描',
  '扫描尚未完成': '扫描尚未完成，请稍候',
  '扫描尚未完成，无法复印': '请等待扫描完成后再复印',
  '扫描尚未完成，无法 OCR': '请等待扫描完成后再识别文字',
  '扫描仪没有返回任何页面（可能是平板无纸或 ADF 无纸/卡纸）': '没有扫描到页面，请检查原稿及进纸器',
  '扫描没有产生任何页面': '没有扫描到页面，请检查原稿及进纸器',
  '所有页面都被判定为空白页': '所有页面均为空白，请检查原稿位置或关闭跳过空白页',
  '系统未安装 SANE（scanimage），无法使用 SANE 扫描仪': '服务未安装 SANE，无法使用此扫描仪',
  'PDF 尚未生成（扫描时 format=pdf 才会合并）': '未生成 PDF，请在扫描前选择 PDF 格式',
  '页码超出范围': '页码超出范围', '扫描页不存在': '扫描页不存在', '没有扫描页': '没有扫描页',
  '系统未安装 tesseract OCR': '服务未安装 OCR 功能', '尚未识别文字': '尚未识别文字',
  'lang 只能是 chi_sim+eng、chi_sim 或 eng': '识别语言无效，请选择简体中文或英文',
  '必须选择打印机': '请选择打印机', '打印机不存在': '所选打印机不存在',
  '必须提供有效文件 ID 和打印机': '请选择打印机并确认扫描文件仍可用',
  'color 只能是 color 或 monochrome': '复印颜色只能选择彩色或黑白',
  'duplex 参数无效': '请选择有效的复印双面设置',
  'scale_percent 必须在 10 到 400 之间': '缩放比例须为 10%–400% 的整数',
  'scale 不是 custom 时不能设置 scale_percent': '只有自定义缩放可设置百分比',
  '纸张不支持': '纸张不支持',
  '请求超时，请稍后重试': '请求超时，请稍后重试',
  '无法连接服务，请检查网络或服务状态': '无法连接服务，请检查网络或服务状态',
  '会话已过期，请重新登录': '会话已过期，请重新登录',
}))

function localizedError(error: unknown, fallback: string): string {
  const message = (typeof error === 'string' ? error : errorMessage(error)).trim()
  const known = safeMessages.get(message)
  if (known) return known
  // Driver and CUPS details may include device IDs, addresses or file paths.
  if (message.startsWith('扫描仪离线：')) return '扫描仪已离线，请检查连接'
  if (/无纸|卡纸/.test(message)) return '请检查原稿和进纸器是否缺纸或卡纸'
  if (/^(?:SANE 扫描失败|eSCL (?:扫描请求失败|启动扫描失败)|获取扫描页失败)/.test(message)) return '无法从扫描仪读取页面，请检查连接和原稿'
  if (message.startsWith('扫描后处理失败：')) return '扫描页处理失败，请检查扫描设置'
  if (message.startsWith('扫描文件合并失败：')) return '无法将扫描页合并为复印文件'
  if (message.startsWith('打印失败（扫描已完成）：')) return '扫描已完成，请检查打印机和打印服务'
  if (message.startsWith('打印参数不被支持：')) return '所选打印机不支持这些复印设置，请检查纸张、颜色、双面和份数'
  if (message.startsWith('orientation 参数无效：')) return '请选择有效的纸张方向'
  if (message.startsWith('scale 参数无效：')) return '请选择有效的缩放方式'
  const copyLimit = /^份数必须在 1 到 (\d+) 之间$/.exec(message)
  if (copyLimit) return `复印份数须为 1–${copyLimit[1]} 的整数`
  return fallback
}

const scannerLabel = computed(() => {
  const label = props.scanner.trim().replace(/^(?:sane:\/?)+/i, '')
    .replace(/^brother4:bus[^\s]*\s*/i, '').trim()
  // Only keep a human-looking label, not a URI, driver identifier or opaque ID.
  return /^[\p{L}\p{N}][\p{L}\p{N} .()_-]* [\p{L}\p{N} .()_-]+$/u.test(label) && /\p{L}/u.test(label)
    ? label : '已选择扫描仪'
})

const settings = reactive({ mode: 'color', resolution: 300, source: 'flatbed', paper: 'a4', width: 210 as number | string, height: 297 as number | string, format: 'pdf', duplex: false, skipBlank: false, ocr: false })
const print = reactive({ copies: 1 as number | string, paper: 'iso_a4_210x297mm', color: 'monochrome', duplex: 'none', orientation: 'portrait', scale: 'fit', scalePercent: 100 as number | string })
const scan = ref<Scan | null>(null)
const page = ref(1)
const busy = ref(false)
const cancelling = ref(false)
const printing = ref(false)
const printed = ref(false)
const recognizing = ref(false)
const confirmed = ref(false)
const previewLoaded = ref(false)
const previewFailed = ref(false)
const scanError = ref('')
const printError = ref('')
const ocrError = ref('')
const downloadError = ref('')
const pollError = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined
let generation = 0

const isActive = (status?: string) => status === 'queued' || status === 'scanning' || status === 'processing'
const active = computed(() => isActive(scan.value?.status))
const complete = computed(() => scan.value?.status === 'completed')
const pageCount = computed(() => scan.value?.pages?.length ?? 0)
const scanPath = (id: string) => `/scans/${encodeURIComponent(id)}`
const previewURL = computed(() => complete.value && scan.value && pageCount.value ? `/api/v1${scanPath(scan.value.id)}/page?n=${page.value}` : '')
const canCopy = computed(() => props.copy && !!props.printer && !!previewURL.value && previewLoaded.value && confirmed.value && !printing.value && !printed.value)
const sourceAdjusted = computed(() => scan.value?.params?.source && scan.value.params.source !== settings.source && !props.scanId)
const duplexAdjusted = computed(() => settings.source === 'adf' && settings.duplex && scan.value?.params?.duplex === false && !props.scanId)
const formatLabel = computed(() => String(scan.value?.params?.format || settings.format).toUpperCase())

function stopPolling() {
  clearTimeout(timer)
  timer = undefined
}

function acceptScan(job: Scan, current: number, autoOCR: boolean) {
  scan.value = job
  if (job.status === 'failed') scanError.value = localizedError(job.error, '请检查扫描仪和原稿后重试')
  if (isActive(job.status)) timer = setTimeout(() => void refresh(job.id, current, autoOCR), 1000)
  if (job.status === 'completed' && autoOCR && !job.ocr_ready && job.pages?.length) void recognize()
}

let automaticOCR = false
async function refresh(id: string, current: number, autoOCR = automaticOCR) {
  pollError.value = false
  try {
    const result = await api<{ scan: Scan }>(scanPath(id))
    if (current !== generation) return
    scanError.value = ''
    acceptScan(result.scan, current, autoOCR)
  } catch (error) {
    if (current !== generation) return
    scanError.value = localizedError(error, '无法获取扫描状态，请重试查询')
    pollError.value = true
  }
}

function resetResult() {
  stopPolling()
  generation++
  scan.value = null
  page.value = 1
  confirmed.value = previewLoaded.value = previewFailed.value = pollError.value = printed.value = false
  busy.value = cancelling.value = printing.value = recognizing.value = false
  scanError.value = printError.value = ocrError.value = downloadError.value = ''
  automaticOCR = false
}

async function startScan() {
  if (busy.value || active.value || printing.value || recognizing.value || !props.scanner) return
  const width = Number(settings.width)
  const height = Number(settings.height)
  if (settings.paper === 'custom' && !(width >= 10 && width <= 400 && height >= 10 && height <= 600)) {
    scanError.value = '纸张宽度须为 10–400 毫米，高度须为 10–600 毫米'
    return
  }
  resetResult()
  const current = generation
  automaticOCR = settings.ocr
  busy.value = true
  const region = settings.paper === 'letter' ? { x: 0, y: 0, width_mm: 215.9, height_mm: 279.4 }
    : settings.paper === 'custom' ? { x: 0, y: 0, width_mm: width, height_mm: height } : undefined
  try {
    const { scan: job } = await api<{ scan: Scan }>('/scans', { method: 'POST', body: {
      scanner: props.scanner, source: settings.source, mode: settings.mode, resolution: settings.resolution,
      paper: region ? 'custom' : settings.paper, region, format: settings.format,
      duplex: settings.source === 'adf' && settings.duplex,
      blank_page_removal: settings.source === 'adf' && settings.skipBlank,
    } })
    if (current === generation) acceptScan(job, current, automaticOCR)
  } catch (error) {
    if (current === generation) scanError.value = localizedError(error, '无法启动扫描，请检查扫描仪后重试')
  } finally {
    if (current === generation) busy.value = false
  }
}

async function cancelScan() {
  if (!scan.value || cancelling.value || !['queued', 'scanning'].includes(scan.value.status)) return
  const current = generation
  cancelling.value = true
  try {
    await api(`${scanPath(scan.value.id)}/cancel`, { method: 'POST' })
    // The Go response is the pre-cancel snapshot; polling supplies the final state.
  } catch (error) {
    if (current === generation) {
      scanError.value = localizedError(error, '无法取消扫描')
      cancelling.value = false
    }
  }
}

function retryStatus() {
  const id = scan.value?.id || props.scanId
  if (id && pollError.value) void refresh(id, generation)
}

function changePage(offset: number) {
  page.value = Math.min(pageCount.value, Math.max(1, page.value + offset))
}

async function convertImage(blob: Blob, format: 'jpg' | 'png') {
  const mime = format === 'jpg' ? 'image/jpeg' : 'image/png'
  if (blob.type === mime) return blob
  const image = await createImageBitmap(blob)
  try {
    const canvas = document.createElement('canvas')
    canvas.width = image.width
    canvas.height = image.height
    const context = canvas.getContext('2d', { alpha: false })
    if (!context) throw new Error('Canvas unavailable')
    context.fillStyle = '#fff'
    context.fillRect(0, 0, image.width, image.height)
    context.drawImage(image, 0, 0)
    return await new Promise<Blob>((resolve, reject) => canvas.toBlob(result => {
      if (result?.type === mime) resolve(result)
      else reject(new Error('Image conversion failed'))
    }, mime, 0.92))
  } finally { image.close() }
}

async function download(format: 'pdf' | 'jpg' | 'png' | 'txt') {
  if (!scan.value || !complete.value) return
  const current = generation
  const image = format === 'jpg' || format === 'png'
  const id = scan.value.id
  const n = page.value
  downloadError.value = ''
  try {
    let blob = await apiBlob(`${scanPath(id)}/download?format=${format}${image ? `&page=${n}` : ''}`)
    // The download API returns stored image bytes, regardless of the requested image extension.
    if (image) blob = await convertImage(blob, format)
    if (current !== generation) return
    const objectURL = URL
    const url = objectURL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = `scan-${id.slice(0, 8)}${image ? `-p${n}` : ''}.${format}`
    anchor.click()
    setTimeout(() => objectURL.revokeObjectURL(url), 1000)
  } catch (error) {
    if (current === generation) downloadError.value = localizedError(error, '无法下载扫描文件')
  }
}

async function recognize() {
  const job = scan.value
  if (!job || !complete.value || !pageCount.value || recognizing.value) return
  const current = generation
  recognizing.value = true
  ocrError.value = ''
  try {
    const { text } = await api<{ text: string }>(`${scanPath(job.id)}/ocr`, { method: 'POST', body: { lang: 'chi_sim+eng' }, timeoutMs: 180000 })
    if (current === generation) scan.value = { ...job, ocr_text: text, ocr_ready: true }
  } catch (error) {
    if (current === generation) ocrError.value = localizedError(error, '无法识别文字，请重试')
  } finally {
    if (current === generation) recognizing.value = false
  }
}

async function submitCopy() {
  if (!scan.value || !canCopy.value) return
  const copies = Number(print.copies)
  const percent = Number(print.scalePercent)
  if (!Number.isInteger(copies) || copies < 1 || copies > 99) { printError.value = '复印份数须为 1–99 的整数'; return }
  if (print.scale === 'custom' && (!Number.isInteger(percent) || percent < 10 || percent > 400)) { printError.value = '缩放比例须为 10%–400% 的整数'; return }
  const current = generation
  printing.value = true
  confirmed.value = false
  printError.value = ''
  try {
    const { job } = await api<{ job: Job }>(`${scanPath(scan.value.id)}/copy`, { method: 'POST', body: {
      printer: props.printer, copies, paper: print.paper, color: print.color, duplex: print.duplex,
      orientation: print.orientation, scale: print.scale, ...(print.scale === 'custom' ? { scale_percent: percent } : {}),
    } })
    if (current === generation) { printed.value = true; emit('printed', job) }
  } catch (error) {
    if (current === generation) printError.value = localizedError(error, '未能确认提交结果，请先检查打印任务，避免重复复印')
  } finally {
    if (current === generation) printing.value = false
  }
}

watch(() => props.scanId, id => {
  resetResult()
  if (id) {
    busy.value = true
    const current = generation
    void refresh(id, current).finally(() => { if (current === generation) busy.value = false })
  }
}, { immediate: true, flush: 'sync' })
watch([() => props.printer, () => props.copy, print], () => { confirmed.value = false; printError.value = '' }, { flush: 'sync' })
watch(previewURL, () => { previewLoaded.value = previewFailed.value = confirmed.value = false }, { flush: 'sync' })
onBeforeUnmount(() => { generation++; stopPolling() })
</script>

<template>
  <section class="scan-workflow" aria-label="扫描与复印">
    <h2>{{ copy ? '扫描后复印' : '扫描文件' }}</h2>
    <p v-if="scanner">扫描仪：{{ scannerLabel }}</p>
    <p v-else class="error">请选择扫描仪</p>
    <fieldset :disabled="busy || active || printing || recognizing" class="options">
      <legend>扫描设置</legend>
      <label>扫描模式<select v-model="settings.mode" name="mode"><option value="color">彩色</option><option value="gray">灰度</option><option value="bw">黑白</option></select></label>
      <label>分辨率<select v-model.number="settings.resolution" name="resolution"><option v-for="dpi in [150, 200, 300, 600]" :key="dpi" :value="dpi">{{ dpi }} DPI</option></select></label>
      <label>扫描来源<select v-model="settings.source" name="source"><option value="flatbed">平板（单页）</option><option value="adf">自动进纸器（ADF，多页）</option></select></label>
      <label>扫描纸张<select v-model="settings.paper" name="scan-paper"><option value="a4">A4</option><option value="a5">A5</option><option value="letter">Letter</option><option value="custom">自定义</option></select></label>
      <template v-if="settings.paper === 'custom'">
        <label>宽度（毫米）<input v-model.number="settings.width" name="width_mm" type="number" min="10" max="400" step="any"></label>
        <label>高度（毫米）<input v-model.number="settings.height" name="height_mm" type="number" min="10" max="600" step="any"></label>
      </template>
      <label>输出格式<select v-model="settings.format" name="format"><option value="pdf">PDF</option><option value="jpg">JPG</option><option value="png">PNG</option></select></label>
      <label class="check"><input v-model="settings.ocr" type="checkbox" name="ocr">完成后识别文字（OCR）</label>
      <template v-if="settings.source === 'adf'">
        <label class="check"><input v-model="settings.duplex" type="checkbox" name="scan-duplex">双面扫描（需设备支持）</label>
        <label class="check"><input v-model="settings.skipBlank" type="checkbox" name="skip-blank">跳过空白页</label>
        <p class="wide">将原稿放入进纸器。PDF 合并为一个文件，JPG 和 PNG 按页下载。部分驱动不会应用双面设置。</p>
      </template>
      <p v-if="settings.paper !== 'a4'" class="wide">扫描尺寸取决于设备和驱动，部分 SANE 扫描仪会使用设备默认尺寸。</p>
    </fieldset>
    <div class="actions">
      <button type="button" class="primary" data-test="start-scan" :disabled="busy || active || printing || recognizing || !scanner" @click="startScan">{{ busy ? '请稍候…' : '开始扫描' }}</button>
      <button v-if="scan?.status === 'queued' || scan?.status === 'scanning'" type="button" :disabled="cancelling" @click="cancelScan">{{ cancelling ? '正在取消…' : '取消扫描' }}</button>
      <button v-if="pollError" type="button" @click="retryStatus">重试查询状态</button>
    </div>
    <p v-if="scanError" class="error" role="alert">{{ scan?.status === 'failed' ? '扫描失败' : '扫描错误' }}：{{ scanError }}</p>
    <div v-if="!scan && !busy" class="panel scan-guide"><h3>{{copy?'复印前预览':'扫描预览'}}</h3><p>平板扫描请将原稿朝下，靠齐定位标记。多页原稿请使用自动进纸器。</p><p>{{copy?'扫描完成后，请检查图像并设置打印参数。只有确认后才会打印。':'扫描完成后，可在这里逐页预览、下载文件或查看文字识别结果。'}}</p></div>
    <div v-if="scan" class="scan-result">
      <p role="status">扫描状态：<strong>{{ statusLabels[scan.status] || '未知状态' }}</strong> {{ scan.progress }}%</p>
      <progress :value="scan.progress" max="100" aria-label="扫描进度"></progress>
      <p v-if="sourceAdjusted">设备调整了扫描来源：{{ scan.params?.source === 'adf' ? '自动进纸器（ADF）' : '平板' }}。</p>
      <p v-if="duplexAdjusted">设备未启用双面扫描。</p>
      <template v-if="complete">
        <template v-if="previewURL">
          <div v-if="pageCount > 1" class="actions">
            <button type="button" :disabled="page === 1" @click="changePage(-1)">上一页</button>
            <span aria-live="polite">第 {{ page }} / {{ pageCount }} 页</span>
            <button type="button" data-test="next-page" :disabled="page === pageCount" @click="changePage(1)">下一页</button>
          </div>
          <img :key="previewURL" class="scan-preview" :src="previewURL" :alt="`扫描第 ${page} 页预览`" @load="previewLoaded = true" @error="previewFailed = true; previewLoaded = false; confirmed = false">
          <p v-if="previewFailed" class="error" role="alert">无法加载本页预览，请检查扫描文件是否仍可用。</p>
        </template>
        <p v-else>扫描完成，但没有可预览页面。</p>
        <div class="actions">
          <button v-if="scan.pdf_ready" type="button" @click="download('pdf')">下载 PDF</button>
          <template v-if="pageCount">
            <button v-if="formatLabel === 'JPG'" type="button" @click="download('jpg')">下载本页 JPG</button>
            <button v-else type="button" @click="download('png')">下载本页 PNG</button>
            <button type="button" :disabled="recognizing" @click="recognize">{{ recognizing ? '正在识别…' : scan.ocr_ready ? '重新识别文字' : '识别文字（OCR）' }}</button>
          </template>
          <button v-if="scan.ocr_ready" type="button" @click="download('txt')">下载识别文本</button>
        </div>
        <p v-if="downloadError" class="error" role="alert">下载失败：{{ downloadError }}</p>
        <p v-if="ocrError" class="error" role="alert">OCR 失败：{{ ocrError }}</p>
        <div v-if="scan.ocr_ready || scan.ocr_text">
          <h3>OCR 结果</h3>
          <pre v-if="scan.ocr_text" class="ocr-text">{{ scan.ocr_text }}</pre>
          <p v-else>未识别到文字。</p>
        </div>
        <fieldset v-if="copy && previewURL" class="options copy-options" :disabled="printing || printed">
          <legend>复印设置</legend>
          <label>复印纸张<select v-model="print.paper" name="paper"><option value="iso_a4_210x297mm">A4</option><option value="iso_a5_148x210mm">A5</option><option value="na_letter_8.5x11in">Letter</option></select></label>
          <label>份数<input v-model.number="print.copies" name="copies" type="number" min="1" max="99"></label>
          <label>颜色<select v-model="print.color" name="color"><option value="monochrome">黑白</option><option value="color">彩色</option></select></label>
          <label>双面<select v-model="print.duplex" name="duplex"><option value="none">单面</option><option value="long-edge">长边翻转</option><option value="short-edge">短边翻转</option></select></label>
          <label>方向<select v-model="print.orientation" name="orientation"><option value="portrait">纵向</option><option value="landscape">横向</option><option value="auto">自动</option></select></label>
          <label>缩放<select v-model="print.scale" name="scale"><option value="fit">适合页面</option><option value="actual">实际大小</option><option value="custom">自定义</option></select></label>
          <label v-if="print.scale === 'custom'">缩放比例（%）<input v-model.number="print.scalePercent" name="scale_percent" type="number" min="10" max="400"></label>
          <label class="check wide"><input v-model="confirmed" type="checkbox" name="confirm-preview" :disabled="!previewLoaded || !printer">我已核对扫描预览和复印设置（将打印全部 {{ pageCount }} 页）</label>
          <button type="button" data-test="submit-copy" :disabled="!canCopy" @click="submitCopy">{{ printing ? '提交中…' : '确认并提交复印' }}</button>
          <p v-if="!printer" class="error wide">请选择打印机后提交。</p>
        </fieldset>
        <p v-if="printed" role="status">复印任务已提交至打印队列。</p>
        <p v-if="printError" class="error" role="alert">复印提交失败：{{ printError }}</p>
      </template>
    </div>
  </section>
</template>

<style scoped>
.scan-workflow .options{border:1px solid #63708370;border-radius:12px;padding:20px;gap:16px;grid-template-columns:repeat(auto-fit,minmax(min(100%,225px),1fr))}
.options legend{padding:0 8px;font-weight:600}.options input[type=checkbox]{width:18px;height:18px;flex:none;accent-color:#a4d875}.scan-guide p{line-height:1.7;margin:.6em 0}.scan-workflow{margin-top:20px}.actions button:not(.primary){background:transparent;color:inherit;border:1px solid #77849b;border-radius:8px;padding:10px 16px;cursor:pointer}

.scan-workflow, .scan-result { display: grid; gap: .8rem; min-width: 0; }
.options { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 150px), 1fr)); gap: .7rem; align-items: end; min-width: 0; }
.options label { display: grid; gap: .3rem; min-width: 0; }
.options label.check { display: flex; align-items: center; gap: .5rem; }
.wide { grid-column: 1 / -1; }
.scan-preview { display: block; max-width: 100%; max-height: 65vh; object-fit: contain; background: #fff; border: 1px solid #888; }
.actions { display: flex; gap: .5rem; flex-wrap: wrap; align-items: center; }
.ocr-text { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 18rem; overflow: auto; }
.error { color: #d65b54; }
</style>
