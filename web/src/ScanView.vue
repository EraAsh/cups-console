<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch, nextTick } from 'vue'
import { api, apiBlob, errorMessage } from './api'
import type { Job, Scan } from './types'

const props = withDefaults(defineProps<{ scanner: string; printer: string; copy: boolean; scanId?: string }>(), { scanId: '' })
const emit = defineEmits<{ printed: [job: Job] }>()
const scan = ref<Scan | null>(null)
const busy = ref(false)
const error = ref('')
const ocrText = ref('')
const copies = ref(1)
const paper = ref('iso_a4_210x297mm')
const color = ref('monochrome')
const duplex = ref('none')
let timer: ReturnType<typeof setInterval> | undefined
let generation = 0
const active = computed(() => !!scan.value && ['queued', 'scanning'].includes(scan.value.status))
const previewURL = computed(() => scan.value?.pages?.length && scan.value.status === 'completed' ? `/api/v1/scans/${encodeURIComponent(scan.value.id)}/page?n=1` : '')

async function refresh(id: string) {
  try {
    const result = await api<{ scan: Scan }>(`/scans/${encodeURIComponent(id)}`)
    scan.value = result.scan
    if (result.scan.status === 'failed' || result.scan.status === 'cancelled') error.value = result.scan.error || `扫描${result.scan.status === 'failed' ? '失败' : '已取消'}`
    if (!['queued', 'scanning'].includes(result.scan.status) && timer) { clearInterval(timer); timer = undefined }
  } catch (e) { error.value = errorMessage(e); if (timer) { clearInterval(timer); timer = undefined } }
}
async function startScan() {
  if (!props.scanner) { error.value = '请选择扫描仪'; return }
  busy.value = true; error.value = ''; ocrText.value = ''
  try {
    const result = await api<{ scan: Scan }>('/scans', { method: 'POST', body: { scanner: props.scanner, source: 'flatbed', mode: 'Color', resolution: 300, paper: 'A4', format: 'pdf' } })
    scan.value = result.scan
    if (timer) clearInterval(timer)
    timer = setInterval(() => { if (scan.value) void refresh(scan.value.id) }, 1000)
  } catch (e) { error.value = errorMessage(e) } finally { busy.value = false }
}
async function download(format = 'pdf') {
  if (!scan.value) return
  try {
    const blob = await apiBlob(`/scans/${encodeURIComponent(scan.value.id)}/download${format === 'pdf' ? '' : `?format=${format}`}`)
    const url = URL.createObjectURL(blob); const a = document.createElement('a'); a.href = url; a.download = `scan-${scan.value.id}.${format}`; a.click(); URL.revokeObjectURL(url)
  } catch (e) { error.value = errorMessage(e) }
}
async function recognize() {
  if (!scan.value) return
  busy.value = true; error.value = ''
  try { const result = await api<{ text: string }>(`/scans/${encodeURIComponent(scan.value.id)}/ocr`, { method: 'POST', body: { lang: 'chi_sim+eng' } }); ocrText.value = result.text; scan.value.ocr_ready = true }
  catch (e) { error.value = `OCR 失败：${errorMessage(e)}` } finally { busy.value = false }
}
async function submitCopy() {
  if (!scan.value || scan.value.status !== 'completed') { error.value = '请先完成扫描并确认预览'; return }
  if (!props.printer) { error.value = '请选择打印机'; return }
  busy.value = true; error.value = ''
  try {
    const result = await api<{ job: Job }>(`/scans/${encodeURIComponent(scan.value.id)}/copy`, { method: 'POST', body: { printer: props.printer, copies: Number(copies.value), color: color.value, duplex: duplex.value, paper: paper.value, orientation: 'portrait', scale: 'fit' } })
    emit('printed', result.job)
  } catch (e) { error.value = `复印提交失败：${errorMessage(e)}` } finally { busy.value = false }
}
watch(() => props.scanId, (id) => { generation++; if (timer) clearInterval(timer); timer = undefined; scan.value = null; error.value = ''; if (id) { void refresh(id); timer = setInterval(() => { if (scan.value) void refresh(scan.value.id) }, 1000) } }, { immediate: true })
onBeforeUnmount(() => { generation++; if (timer) clearInterval(timer) })
</script>

<template>
  <section class="scan-workflow" aria-label="扫描与复印">
    <h2>{{ copy ? '扫描后复印' : '扫描文件' }}</h2>
    <p v-if="scanner">扫描仪：{{ scanner }}</p><p v-else class="error">请选择扫描仪</p>
    <button type="button" :disabled="busy || active || !scanner" @click="startScan">{{ active ? `扫描中 ${scan?.progress ?? 0}%` : '开始扫描' }}</button>
    <div v-if="scan" class="scan-result" aria-live="polite">
      <p>扫描状态：<strong>{{ scan.status }}</strong> <span>{{ scan.progress }}%</span></p>
      <p v-if="scan.status === 'failed' || scan.status === 'cancelled'" class="error">{{ scan.error || '扫描未完成' }}</p>
      <template v-if="scan.status === 'completed'">
        <img v-if="previewURL" class="scan-preview" :src="previewURL" alt="扫描第一页预览">
        <p v-else>扫描完成，但没有可预览页面。</p>
        <div class="actions"><button type="button" @click="download('pdf')">下载 PDF</button><button type="button" @click="recognize" :disabled="busy">{{ busy ? '处理中…' : '识别全文 OCR' }}</button></div>
        <pre v-if="ocrText || scan.ocr_text" class="ocr-text">{{ ocrText || scan.ocr_text }}</pre>
        <div v-if="copy" class="copy-options">
          <h3>复印设置（确认预览后提交）</h3>
          <label>纸张<select v-model="paper"><option value="iso_a4_210x297mm">A4</option><option value="iso_a5_148x210mm">A5</option><option value="na_letter_8.5x11in">Letter</option></select></label>
          <label>份数<input v-model.number="copies" type="number" min="1" max="99"></label>
          <label>颜色<select v-model="color"><option value="monochrome">黑白</option><option value="color">彩色</option></select></label>
          <label>双面<select v-model="duplex"><option value="none">单面</option><option value="long-edge">长边翻转</option><option value="short-edge">短边翻转</option></select></label>
          <button type="button" :disabled="busy || !printer || copies < 1 || copies > 99" @click="submitCopy">{{ busy ? '提交中…' : '确认并提交复印' }}</button>
          <p v-if="!printer" class="error">请选择打印机后提交。</p>
        </div>
      </template>
    </div>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
  </section>
</template>

<style scoped>
.scan-workflow{display:grid;gap:.8rem}.scan-result,.copy-options{display:grid;gap:.7rem}.scan-preview{display:block;max-width:100%;max-height:65vh;object-fit:contain;background:#fff;border:1px solid #888}.copy-options{grid-template-columns:repeat(auto-fit,minmax(130px,1fr));align-items:end}.copy-options h3{grid-column:1/-1}.copy-options label{display:grid;gap:.3rem}.actions{display:flex;gap:.5rem;flex-wrap:wrap}.ocr-text{white-space:pre-wrap;max-height:18rem;overflow:auto}.error{color:#d65b54}
</style>
