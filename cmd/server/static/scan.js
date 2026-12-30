const $=s=>document.querySelector(s);
const state={scan:null,timer:null,caps:null};
const AUTH=()=>`Bearer ${localStorage.getItem('cups-api-token')||''}`;
function esc(v){return String(v??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))}
async function api(path,options={}){options.headers={...(options.headers||{}),Authorization:AUTH()};const r=await fetch('/api/v1'+path,options);const data=await r.json().catch(()=>({error:'服务返回了无效响应'}));if(!r.ok)throw new Error(data.error||`请求失败 ${r.status}`);return data}

async function loadScanners(){
  $('#scanner-list').textContent='正在发现扫描仪…';
  try{
    const d=await api('/scanners');
    const list=d.scanners||[];
    $('#scanner').innerHTML='<option value="">选择扫描仪</option>'+list.map(s=>`<option value="${esc(s.id)}">${esc(s.name)}（${esc(s.connection)}${s.online?'':' 离线'}）</option>`).join('');
    $('#scanner-list').innerHTML=list.length?list.map(s=>{
      const c=s.capabilities||{};const bits=[];
      if(c.flatbed)bits.push('平板');if(c.adf)bits.push('ADF');if(c.duplex)bits.push('双面');
      if(c.color_modes?.length)bits.push(c.color_modes.join('/'));if(c.resolutions?.length)bits.push(c.resolutions.join('/')+' dpi');
      if(c.max_width_mm)bits.push(`${c.max_width_mm}×${c.max_height_mm} mm`);
      return `<div class="${s.online?'ok':'warn'}" style="margin:4px 0">${esc(s.name)} · ${esc(s.connection)} · ${s.online?'在线':'离线'}${bits.length?' · '+esc(bits.join(' · ')):''}${c.unknown?' · 能力未知':''}${s.error?' · '+esc(s.error):''}</div>`;
    }).join(''):'<div class="warn">未发现扫描仪</div>';
    if(list.length&&!$('#scanner').value)$('#scanner').value=list[0].id;
  }catch(e){$('#scanner-list').innerHTML=`<div class="warn">${esc(e.message)}</div>`}
}

async function loadPrinters(){
  try{
    const d=await api('/devices');
    $('#printer').innerHTML='<option value="">选择打印机</option>'+d.devices.map(x=>`<option value="${esc(x.name)}">${esc(x.name)}</option>`).join('');
    if(d.devices.length)$('#printer').value=d.devices[0].name;
    await loadPrinterCaps();
  }catch(e){$('#copy-status').textContent=e.message}
}
async function loadPrinterCaps(){
  const n=$('#printer').value;if(!n)return;
  try{const d=await api(`/printers/${encodeURIComponent(n)}/capabilities`);state.caps=d.capabilities;
    $('#print-paper').innerHTML='<option value="">设备默认</option>'+(d.capabilities.paper_sizes||[]).map(p=>`<option value="${esc(p.raw_name||p.name)}">${esc(p.name)}</option>`).join('');
  }catch(e){}
}

function collectParams(){
  const p=$('#paper').value;
  const params={scanner:$('#scanner').value,source:$('#source').value,mode:$('#mode').value,resolution:Number($('#resolution').value),paper:p,format:$('#format').value,duplex:$('#duplex').checked,blank_page_removal:$('#blank-removal').checked,auto_crop:$('#auto-crop').checked,auto_rotate:$('#auto-rotate').checked,enhance:$('#enhance').checked};
  if(p==='custom')params.region={width_mm:Number($('#region-w').value),height_mm:Number($('#region-h').value)};
  return params;
}

async function startScan(){
  if(!$('#scanner').value){$('#scan-status').textContent='请先选择扫描仪';return}
  $('#scan-status').textContent='正在提交扫描任务…';
  try{
    const d=await api('/scans',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(collectParams())});
    state.scan=d.scan;$('#cancel-scan').disabled=false;
    poll();
  }catch(e){$('#scan-status').textContent=e.message}
}

function poll(){
  clearTimeout(state.timer);
  if(!state.scan)return;
  state.timer=setTimeout(async()=>{
    try{
      const d=await api('/scans/'+state.scan.id);state.scan=d.scan;
      $('#progress-bar').style.width=(d.scan.progress||0)+'%';
      $('#scan-status').textContent=`状态：${d.scan.status} · ${d.scan.progress||0}%${d.scan.error?' · '+d.scan.error:''}`;
      if(d.scan.status==='completed'){
        $('#cancel-scan').disabled=true;
        const pages=d.scan.pages||[];
        $('#page-list').innerHTML=pages.map((p,i)=>`<img src="" data-page="${i+1}" alt="第 ${i+1} 页">`).join('');
        for(const img of document.querySelectorAll('#page-list img')){
          const r=await fetch(`/api/v1/scans/${d.scan.id}/page?n=${img.dataset.page}`,{headers:{Authorization:AUTH()}});
          if(r.ok){img.src=URL.createObjectURL(await r.blob())}
        }
        return;
      }
      if(d.scan.status==='failed'||d.scan.status==='cancelled'){$('#cancel-scan').disabled=true;return}
      poll();
    }catch(e){$('#scan-status').textContent=e.message}
  },1000);
}

async function download(fmt){
  if(!state.scan)return;
  const r=await fetch(`/api/v1/scans/${state.scan.id}/download?format=${fmt}`,{headers:{Authorization:AUTH()}});
  if(!r.ok){const j=await r.json().catch(()=>({error:'下载失败'}));$('#ocr-status').textContent=j.error||'下载失败';return}
  const blob=await r.blob();const a=document.createElement('a');a.href=URL.createObjectURL(blob);a.download=`scan-${state.scan.id.slice(0,8)}.${fmt}`;a.click();
}

async function doOCR(){
  if(!state.scan){$('#ocr-status').textContent='请先完成一次扫描';return}
  $('#ocr-status').textContent='正在识别…';
  try{const d=await api(`/scans/${state.scan.id}/ocr`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({lang:$('#ocr-lang').value})});$('#ocr-text').value=d.text;$('#ocr-status').textContent=`识别完成：${d.pages} 页`}
  catch(e){$('#ocr-status').textContent=e.message}
}

async function doCopy(){
  if(!state.scan||state.scan.status!=='completed'){$('#copy-status').textContent='请先完成扫描';return}
  $('#copy-status').textContent='正在提交复印…';
  try{
    const body={printer:$('#printer').value,copies:Number($('#copies').value),color:$('#color').value,duplex:$('#duplex-print').value,paper:$('#print-paper').value,orientation:$('#orientation').value,scale:$('#scale').value};
    const d=await api(`/scans/${state.scan.id}/copy`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
    $('#copy-status').textContent=`复印任务 ${d.job.id.slice(0,8)} 已提交（${d.job.status}）`;
  }catch(e){$('#copy-status').textContent=e.message}
}

$('#token').value=localStorage.getItem('cups-api-token')||'';
$('#save-token').onclick=()=>{localStorage.setItem('cups-api-token',$('#token').value.trim());loadScanners();loadPrinters()};
$('#reload-scanners').onclick=loadScanners;
$('#paper').onchange=()=>{$('#region-row').style.display=$('#paper').value==='custom'?'flex':'none'};
$('#printer').onchange=loadPrinterCaps;
$('#start-scan').onclick=startScan;
$('#cancel-scan').onclick=async()=>{if(!state.scan)return;try{await api(`/scans/${state.scan.id}/cancel`,{method:'POST'});$('#scan-status').textContent='已请求取消'}catch(e){$('#scan-status').textContent=e.message}};
$('#start-ocr').onclick=doOCR;
$('#download-txt').onclick=()=>download('txt');
$('#download-pdf').onclick=()=>download('pdf');
$('#do-copy').onclick=doCopy;
loadScanners();loadPrinters();
