export interface PrinterDevice {
  name: string
  state?: string
  state_reasons?: string[]
  info?: string
  location?: string
  make_model?: string
  is_default?: boolean
  accepting?: boolean
  jobs?: number
}

export interface PaperSize {
  name: string
  raw_name?: string
  width_mm?: number
  height_mm?: number
}

export interface PrinterCapabilities {
  state?: string
  state_reasons?: string[]
  source?: string
  color_supported?: boolean
  duplex_supported?: boolean
  paper_sizes?: PaperSize[]
  paper_types?: string[]
  trays?: string[]
  sources?: string[]
  default_paper?: string
  max_copies?: number
  warnings?: string[]
}

export interface ScannerCapabilities {
  flatbed?: boolean
  adf?: boolean
  duplex?: boolean
  color_modes?: string[]
  sources?: string[]
  resolutions?: number[]
  max_width_mm?: number
  max_height_mm?: number
  unknown?: boolean
}

export interface ScannerDevice {
  id: string
  name: string
  connection?: string
  vendor?: string
  model?: string
  online?: boolean
  error?: string
  capabilities?: ScannerCapabilities
}

export interface CapabilitiesResponse {
  capabilities: PrinterCapabilities
}

export interface Job {
  id: string
  file_id?: string
  cups_job_id?: string
  kind?: string
  filename: string
  printer: string
  status: string
  status_source?: string
  copies: number
  color?: string
  duplex?: string
  paper?: string
  paper_type?: string
  tray?: string
  error?: string
  message?: string
  created_at?: string
  submitted_at?: string
  updated_at?: string
}

export interface Scan {
  id: string
  scanner: string
  status: string
  progress: number
  pages?: string[]
  pdf_ready?: boolean
  error?: string
  ocr_text?: string
  ocr_ready?: boolean
  created_at?: string
  updated_at?: string
  expires_at?: string
  params?: Record<string, unknown>
}

export interface TokenResponse {
  token?: string
  expires_at?: string
  authenticated?: boolean
}

export interface SessionInfo {
  authenticated: boolean
  expires_at?: string
}

export interface Message {
  message: string
  code?: string
}

export interface IDCardSession {
  id: string
  expires_at?: string
  created_at?: string
}

export interface IDCardState {
  session_id?: string
  uploaded?: { front?: boolean; back?: boolean }
  corners?: { front?: number[][] | null; back?: number[][] | null }
  warnings?: { front?: Message[]; back?: Message[] } | Message[]
  layout?: IDCardLayout
  expires_at?: string
}

export interface IDCardLayout {
  paper: string
  orientation: string
  arrangement: string
  copies_per_page: number
  card_scale: string
  card_scale_percent?: number
  gap_mm: number
  margin_mm: number
  border: boolean
  rounded: boolean
  crop_marks: boolean
  labels: boolean
  offset_x_mm: number
  offset_y_mm: number
  watermark?: {
    text: string
    position: string
    angle: number
    opacity: number
    font_size: number
  }
}

export interface LayoutInfo {
  page_w_mm?: number
  page_h_mm?: number
  card_w_mm?: number
  card_h_mm?: number
  pages?: number
  dpi?: number
}

export interface HealthStatus {
  status?: string
  version?: string
  time?: string
  cups?: string
  db?: string
  devices?: { printers?: number; scanners?: number }
  warnings?: string[]
  [key: string]: unknown
}

export interface Preset {
  id: string
  name: string
  description?: string
  printer?: string
  options?: Record<string, unknown>
  is_default?: boolean
  builtin?: boolean
  created_at?: string
  updated_at?: string
  [key: string]: unknown
}

export interface PaperPreset {
  id: string
  name: string
  width_mm: number
  height_mm: number
  [key: string]: unknown
}

export interface PrintJobRequest {
  file_id: string
  printer: string
  copies?: number
  color?: string
  duplex?: string
  paper?: string
  paper_type?: string
  tray?: string
  orientation?: string
  scale?: string
  pages?: string
  margin_mm?: number
  watermark?: string
  preset_id?: string
  custom_paper?: { width_mm: number; height_mm: number; name?: string }
  [key: string]: unknown
}
