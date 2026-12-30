const $=s=>document.querySelector(s);
const state={file:null,fileId:null,caps:null,preview:{kind:'',pages:0,page:1},previewURL:null,presets:[],paperPresets:[]};

function esc(v){return String(v??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))}
async function api(path,options={}){options.headers={...(options.headers||{}),Authorization:`Bearer ${localStorage.getItem('cups-api-token')||''}`};const r=await fetch('/api/v1'+path,options);const data=await r.json().catch(()=>({error:'服务返回了无效响应'}));if(!r.ok)throw new Error(data.error||`请求失败 ${r.status}`);return data}

function optionsHTML(list,blankLabel){
  let html=blankLabel?`<option value="">${esc(blankLabel)}</option>`:'';
  for(const item of list||[]){const value=typeof item==='string'?item:item.value;const label=typeof item==='string'?item:item.label;html+=`<option value="${esc(value)}">${esc(label)}</option>`}
  return html;
}

function applyCapabilities(c){
  state.caps=c;
  const paper=$('#paper'),keep=paper.value;
  let paperOpts='<option value="">设备默认</option>';
  for(const p of c.paper_sizes||[]){
    const dims=(p.width_mm&&p.height_mm)?`${Math.round(p.width_mm)}×${Math.round(p.height_mm)} mm`:'尺寸未知';
    paperOpts+=`<option value="${esc(p.raw_name||p.name)}">${esc(p.name)} · ${dims}</option>`;
  }
  paperOpts+='<option value="__custom__">自定义纸张…</option>';
  paper.innerHTML=paperOpts;
  const def=c.default_paper_size?(c.default_paper_size.raw_name||c.default_paper_size.name):'';
  paper.value=(keep&&[...paper.options].some(o=>o.value===keep))?keep:(def||'');

  const types=c.paper_types||[],trays=c.input_trays||[];
  $('#paper-type').innerHTML=optionsHTML(types,types.length?'设备默认':'设备未返回纸张类型');
  $('#tray').innerHTML=optionsHTML(trays,trays.length?'设备默认':'设备未返回纸盒信息');

  const color=$('#color'),duplex=$('#duplex'),copies=$('#copies');
  color.innerHTML=c.color_supported===true?'<option value="monochrome">黑白</option><option value="color">彩色</option>':'<option value="monochrome">黑白</option>';
  const modes=Array.isArray(c.duplex_modes)?c.duplex_modes:[];
  duplex.innerHTML='<option value="none">单面</option>'+(c.duplex_supported===true&&modes.includes('two-sided-long-edge')?'<option value="long-edge">双面（长边）</option>':'')+(c.duplex_supported===true&&modes.includes('two-sided-short-edge')?'<option value="short-edge">双面（短边）</option>':'');
  copies.max=effectiveCopyLimit(c);
  if(Number(copies.value)>Number(copies.max))copies.value=copies.max;

  const noneOpt=$('#margin-mode').querySelector('option[value="none"]');
  if(noneOpt){noneOpt.disabled=c.borderless_supported!==true;if(noneOpt.disabled&&$('#margin-mode').value==='none')$('#margin-mode').value='default'}
  $('#margin-hint').textContent=c.borderless_supported===true?'设备支持无边距':(c.borderless_supported===false?'设备不支持无边距，仅可选默认或自定义边距':'无边距能力未知，已禁用');

  $('#capability-status').textContent=`状态：${c.state||'unknown'}；能力来源：${c.source||'unknown'}${c.state_reasons?.length?'；原因：'+c.state_reasons.join(', '):''}`;
  updatePaperUI();
}

function updatePaperUI(){
  const custom=$('#paper').value==='__custom__';
  $('#custom-paper').classList.toggle('hidden',!custom);
  const c=state.caps||{};
  let info='';
  if(custom){
    const w=Number($('#custom-width').value),h=Number($('#custom-height').value),u=$('#custom-unit').value;
    info=(w>0&&h>0)?`自定义 ${w} × ${h} ${u}${u==='inch'?`（${(w*25.4).toFixed(1)} × ${(h*25.4).toFixed(1)} mm）`:''}`:'请输入自定义纸张宽高（50–1200 mm）';
  }else if($('#paper').value){
    const p=(c.paper_sizes||[]).find(x=>(x.raw_name||x.name)===$('#paper').value);
    info=p?(p.width_mm&&p.height_mm?`${p.name}：${p.width_mm} × ${p.height_mm} mm`:`${p.name}：尺寸未返回`):'';
  }else{info='使用设备默认纸张'}
  $('#paper-info').textContent=info;
  renderPreview();
}

function loadCapabilities(refresh=false){
  const n=$('#printer').value;if(!n)return Promise.resolve();
  return api(`/printers/${encodeURIComponent(n)}/capabilities${refresh?'?refresh=1':''}`).then(d=>applyCapabilities(d.capabilities)).catch(e=>{
    state.caps=null;$('#capability-status').textContent='能力加载失败：'+e.message;
    $('#color').innerHTML='<option value="monochrome">黑白</option>';$('#duplex').innerHTML='<option value="none">单面</option>';
    $('#copies').max=1;$('#paper').innerHTML='<option value="">设备默认</option>';$('#paper-type').innerHTML='<option value="">纸张能力未知</option>';$('#tray').innerHTML='<option value="">纸盒能力未知</option>';
    $('#paper-info').textContent='打印机能力未知，使用保守选项';
    const noneOpt=$('#margin-mode').querySelector('option[value="none"]');if(noneOpt)noneOpt.disabled=true;
    renderPreview();
  });
}

async function loadDevices(){
  const box=$('#devices'),select=$('#printer');try{
    const keep=select.value;const data=await api('/devices');
    select.innerHTML='<option value="">选择打印机</option>';box.innerHTML='';
    if(!data.devices.length){box.innerHTML='<div class="empty">未发现 CUPS 打印机</div>';return}
    data.devices.forEach(d=>{const option=document.createElement('option');option.value=d.name;option.textContent=d.name;select.append(option);
      const el=document.createElement('div');el.className='device';el.innerHTML=`<span class="badge ${d.state==='offline'?'offline':''}">${esc(d.state)}</span><strong>${esc(d.display_name||d.name)}</strong><span class="sub">${esc(d.device_uri||'CUPS 队列')}</span>`;box.append(el)});
    if(keep&&[...select.options].some(o=>o.value===keep))select.value=keep;
  }catch(e){box.innerHTML=`<div class="empty">${esc(e.message)}</div>`;select.innerHTML='<option value="">CUPS 不可用</option>'}
}

async function health(){try{const h=await api('/health');$('#health').textContent=h.cups_available?'CUPS 已连接':'CUPS 未安装';$('#health').style.background=h.cups_available?'#e8f7ed':'#fff2d6';$('#health').style.color=h.cups_available?'#19763b':'#9a6700'}catch(e){$('#health').textContent='服务异常'}}

function pageRanges(){
  const mode=$('#page-mode').value;
  if(mode==='all')return 'all';
  if(mode==='odd'||mode==='even')return mode;
  const from=Number($('#page-from').value),to=Number($('#page-to').value);
  if(mode==='single')return String(from);
  return `${from}-${to}`;
}

function collectMargins(){
  const mode=$('#margin-mode').value;
  if(mode==='default')return undefined;
  if(mode==='none')return {top:0,bottom:0,left:0,right:0,unit:'mm'};
  return {top:Number($('#margin-top').value),bottom:Number($('#margin-bottom').value),left:Number($('#margin-left').value),right:Number($('#margin-right').value),unit:'mm'};
}

function collectOptions(){
  const o={};
  const p=$('#paper').value;
  if(p==='__custom__')o.custom_paper={width:Number($('#custom-width').value),height:Number($('#custom-height').value),unit:$('#custom-unit').value};
  else if(p)o.paper=p;
  if($('#paper-type').value)o.paper_type=$('#paper-type').value;
  if($('#tray').value)o.tray=$('#tray').value;
  o.orientation=$('#orientation').value;
  o.scale=$('#scale').value;if(o.scale==='custom')o.scale_percent=Number($('#scale-percent').value);
  o.page_ranges=pageRanges();
  const m=collectMargins();if(m)o.margins=m;
  if($('#wm-enable').checked&&$('#wm-text').value.trim())o.watermark={text:$('#wm-text').value.trim(),position:$('#wm-position').value,angle:Number($('#wm-angle').value),opacity:Number($('#wm-opacity').value),font_size:Number($('#wm-size').value)};
  o.copies=Number($('#copies').value);o.color=$('#color').value;o.duplex=$('#duplex').value;
  return o;
}

function applyOptionsToForm(o){
  const paper=$('#paper');
  if(o.custom_paper){paper.value='__custom__';$('#custom-width').value=o.custom_paper.width;$('#custom-height').value=o.custom_paper.height;$('#custom-unit').value=o.custom_paper.unit||'mm'}
  else if(o.paper&&[...paper.options].some(x=>x.value===o.paper))paper.value=o.paper;
  if(o.paper_type&&[...$('#paper-type').options].some(x=>x.value===o.paper_type))$('#paper-type').value=o.paper_type;
  if(o.tray&&[...$('#tray').options].some(x=>x.value===o.tray))$('#tray').value=o.tray;
  if(o.orientation)$('#orientation').value=o.orientation;
  if(o.scale){$('#scale').value=o.scale;if(o.scale==='custom'&&o.scale_percent)$('#scale-percent').value=o.scale_percent}
  const pr=o.page_ranges||'all';
  if(pr==='odd'||pr==='even')$('#page-mode').value=pr;
  else if(pr.includes('-')){const[a,b]=pr.split('-');$('#page-mode').value='range';$('#page-from').value=a;$('#page-to').value=b}
  else if(pr!=='all'){$('#page-mode').value='single';$('#page-from').value=pr}
  else $('#page-mode').value='all';
  if(o.margins){const z=o.margins;
    if(!z.top&&!z.bottom&&!z.left&&!z.right&&!$('#margin-mode').querySelector('option[value="none"]').disabled)$('#margin-mode').value='none';
    else{$('#margin-mode').value='custom';$('#margin-top').value=z.top;$('#margin-bottom').value=z.bottom;$('#margin-left').value=z.left;$('#margin-right').value=z.right}
  }else $('#margin-mode').value='default';
  if(o.watermark){$('#wm-enable').checked=true;$('#wm-text').value=o.watermark.text||'';$('#wm-position').value=o.watermark.position||'center';$('#wm-angle').value=o.watermark.angle??45;$('#wm-opacity').value=o.watermark.opacity??0.15;$('#wm-size').value=o.watermark.font_size??48}
  else $('#wm-enable').checked=false;
  if(o.copies)$('#copies').value=Math.min(o.copies,Number($('#copies').max)||o.copies);
  if(o.color)$('#color').value=o.color;if(o.duplex)$('#duplex').value=o.duplex;
  syncConditionalFields();updatePaperUI();
}

function syncConditionalFields(){
  const mode=$('#page-mode').value;
  $('#page-from').disabled=(mode==='all'||mode==='odd'||mode==='even');
  $('#page-to').disabled=(mode!=='range');
  $('#scale-percent').disabled=$('#scale').value!=='custom';
  const custom=$('#margin-mode').value==='custom';
  ['#margin-top','#margin-bottom','#margin-left','#margin-right'].forEach(id=>$(id).disabled=!custom);
}

async function loadPresets(){
  try{
    const [p,pp]=await Promise.all([api('/presets'),api('/paper-presets')]);
    state.presets=p.presets||[];state.paperPresets=pp.paper_presets||[];
    $('#preset').innerHTML='<option value="">选择预设</option>'+state.presets.map(x=>`<option value="${esc(x.name)}">${esc(x.name)}</option>`).join('');
    $('#paper-preset').innerHTML='<option value="">纸张预设</option>'+state.paperPresets.map(x=>`<option value="${esc(x.name)}">${esc(x.name)} (${x.width}×${x.height} ${x.unit})</option>`).join('');
  }catch(e){}
}

async function loadPreviewInfo(){
  if(!state.fileId)return;
  try{
    const d=await api(`/files/${state.fileId}/preview/info`);
    const p=d.preview;state.preview={kind:p.kind,pages:p.pages,page:Math.min(1,p.pages||1),wmm:p.page_width_mm,hmm:p.page_height_mm,wpx:p.width_px,hpx:p.height_px};
    const bits=[p.kind==='pdf'?`PDF · ${p.pages} 页`:'图片'];
    if(p.kind==='pdf'&&p.page_width_mm)bits.push(`${p.page_width_mm} × ${p.page_height_mm} mm`);
    if(p.kind==='image')bits.push(`${p.width_px||'?'} × ${p.height_px||'?'} px`);
    $('#preview-info').textContent=bits.join(' · ');
  }catch(e){state.preview={kind:'',pages:0,page:1};$('#preview-info').textContent='预览不可用：'+e.message;$('#preview-img').classList.add('hidden');return}
  await loadPreviewPage(state.preview.page);
}

async function loadPreviewPage(page){
  if(!state.fileId)return;
  page=Math.max(1,Math.min(page,state.preview.pages||1));state.preview.page=page;
  $('#preview-page').textContent=`${page} / ${state.preview.pages||1}`;
  try{
    const r=await fetch(`/api/v1/files/${state.fileId}/preview?page=${page}`,{headers:{Authorization:`Bearer ${localStorage.getItem('cups-api-token')||''}`}});
    if(!r.ok)throw new Error('预览加载失败');
    const blob=await r.blob();
    if(state.previewURL)URL.revokeObjectURL(state.previewURL);
    state.previewURL=URL.createObjectURL(blob);
    const img=$('#preview-img');img.src=state.previewURL;img.classList.remove('hidden');
    renderPreview();
  }catch(e){$('#preview-info').textContent=e.message}
}

function paperDimensionsMM(){
  const c=state.caps||{};
  if($('#paper').value==='__custom__'){
    let w=Number($('#custom-width').value),h=Number($('#custom-height').value),u=$('#custom-unit').value;
    if(u==='inch'){w*=25.4;h*=25.4}
    return (w>0&&h>0)?[w,h]:[210,297];
  }
  if($('#paper').value){
    const p=(c.paper_sizes||[]).find(x=>(x.raw_name||x.name)===$('#paper').value);
    if(p&&p.width_mm&&p.height_mm)return [p.width_mm,p.height_mm];
  }
  if(c.default_paper_size&&c.default_paper_size.width_mm)return [c.default_paper_size.width_mm,c.default_paper_size.height_mm];
  return [210,297];
}

function renderPreview(){
  const paper=$('#preview-paper'),img=$('#preview-img'),wm=$('#preview-watermark');
  if(!state.fileId||!state.preview.kind){paper.style.display='none';return}
  paper.style.display='block';
  let[dw,dh]=paperDimensionsMM();
  if($('#orientation').value==='landscape'){const t=dw;dw=dh;dh=t}
  paper.style.aspectRatio=`${dw} / ${dh}`;
  const scale=$('#scale').value,pct=Number($('#scale-percent').value)||100;
  let imgWidth='100%';
  if(scale==='custom')imgWidth=Math.min(pct,100)+'%';
  const mode=$('#margin-mode').value;
  let pad='0';
  if(mode==='custom'){const m=collectMargins();pad=`${(m.top/dh*100).toFixed(1)}% ${(m.right/dw*100).toFixed(1)}% ${(m.bottom/dh*100).toFixed(1)}% ${(m.left/dw*100).toFixed(1)}%`}
  $('#preview-stage').style.setProperty('--preview-pad',pad);
  img.style.width=imgWidth;
  img.style.maxHeight='100%';
  if($('#wm-enable').checked&&$('#wm-text').value.trim()){
    wm.textContent=$('#wm-text').value.trim();
    wm.classList.remove('hidden');
    wm.style.opacity=$('#wm-opacity').value;
    wm.style.fontSize=Math.max(8,Number($('#wm-size').value)*0.35)+'px';
    wm.style.transform=`rotate(${-Number($('#wm-angle').value)||0}deg)`;
    wm.dataset.pos=$('#wm-position').value||'center';
  }else{wm.classList.add('hidden')}
  const pr=pageRanges();let want=state.preview.page;
  const m=/(\d+)/.exec(pr);if(m)want=Number(m[1]);
  if(want!==state.preview.page&&want>=1&&want<=state.preview.pages)loadPreviewPage(want);
}

$('#token').value=localStorage.getItem('cups-api-token')||'';
$('#save-token').onclick=()=>{localStorage.setItem('cups-api-token',$('#token').value.trim());loadDevices();health();loadPresets()};

$('#file').addEventListener('change',async e=>{
  state.file=e.target.files[0];$('#print').disabled=!state.file;
  $('#file-info').classList.toggle('hidden',!state.file);
  if(!state.file){state.fileId=null;return}
  $('#file-info').textContent=`${state.file.name} · ${(state.file.size/1024/1024).toFixed(2)} MB · 上传中…`;
  try{
    const fd=new FormData();fd.append('file',state.file);
    const uploaded=await api('/files',{method:'POST',body:fd});
    state.fileId=uploaded.id;
    $('#file-info').textContent=`${state.file.name} · ${(state.file.size/1024/1024).toFixed(2)} MB · 已上传`;
    await loadPreviewInfo();
  }catch(err){$('#file-info').textContent=`${state.file.name} · 上传失败：${err.message}`}
});

$('#print').addEventListener('click',async()=>{
  if(!state.file)return;const msg=$('#message');
  if($('#wm-enable').checked){msg.textContent='水印目前仅支持预览，打印前请关闭水印';return}
  if(!state.fileId){msg.textContent='文件尚未上传完成';return}
  const body={file_id:state.fileId,printer:$('#printer').value,...collectOptions()};
  msg.textContent='提交中…';$('#print').disabled=true;
  try{const job=await api('/print-jobs',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});msg.textContent=`任务 ${job.job.id.slice(0,8)} 已提交，状态：${job.job.status}`;loadJobs()}catch(e){msg.textContent=e.message}finally{$('#print').disabled=false}
});

$('#refresh').onclick=async()=>{await loadDevices();health();if($('#printer').value)await loadCapabilities(true)};
$('#jobs-refresh').onclick=loadJobs;
$('#printer').onchange=()=>loadCapabilities();

['#paper','#custom-width','#custom-height','#custom-unit'].forEach(id=>$(id).addEventListener('change',updatePaperUI));
$('#custom-width').addEventListener('input',updatePaperUI);$('#custom-height').addEventListener('input',updatePaperUI);
$('#scale').addEventListener('change',syncConditionalFields);
$('#page-mode').addEventListener('change',()=>{syncConditionalFields();renderPreview()});
$('#page-from').addEventListener('change',renderPreview);$('#page-to').addEventListener('change',renderPreview);
$('#margin-mode').addEventListener('change',syncConditionalFields);
['#margin-top','#margin-bottom','#margin-left','#margin-right'].forEach(id=>$(id).addEventListener('change',renderPreview));
['#orientation','#scale-percent'].forEach(id=>$(id).addEventListener('change',renderPreview));
['#wm-enable','#wm-angle','#wm-opacity','#wm-size','#wm-text','#wm-position'].forEach(id=>$(id).addEventListener('change',renderPreview));

$('#preview-prev').onclick=()=>{if(state.preview.page>1)loadPreviewPage(state.preview.page-1)};
$('#preview-next').onclick=()=>{if(state.preview.page<state.preview.pages)loadPreviewPage(state.preview.page+1)};

$('#preset').addEventListener('change',()=>{
  const name=$('#preset').value;if(!name)return;
  const found=(state.presets||[]).find(p=>p.name===name);if(found)applyOptionsToForm(found.options||{});
});
$('#save-preset').onclick=async()=>{
  const name=($('#preset-name').value||$('#preset').value||'').trim();if(!name){$('#message').textContent='请填写预设名称';return}
  try{await api('/presets/'+encodeURIComponent(name),{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(collectOptions())});await loadPresets();$('#message').textContent=`预设「${name}」已保存`}catch(e){$('#message').textContent=e.message}
};
$('#delete-preset').onclick=async()=>{
  const name=$('#preset').value;if(!name)return;
  try{await api('/presets/'+encodeURIComponent(name),{method:'DELETE'});await loadPresets();$('#message').textContent=`预设「${name}」已删除`}catch(e){$('#message').textContent=e.message}
};
$('#save-paper-preset').onclick=async()=>{
  if($('#paper').value!=='__custom__'){$('#message').textContent='只有自定义纸张可以保存为纸张预设';return}
  const name=($('#preset-name').value||'').trim()||prompt('纸张预设名称');if(!name)return;
  try{await api('/paper-presets/'+encodeURIComponent(name),{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({width:Number($('#custom-width').value),height:Number($('#custom-height').value),unit:$('#custom-unit').value})});await loadPresets();$('#message').textContent=`纸张预设「${name}」已保存`}catch(e){$('#message').textContent=e.message}
};
$('#paper-preset').addEventListener('change',()=>{
  const name=$('#paper-preset').value;if(!name)return;
  const p=(state.paperPresets||[]).find(x=>x.name===name);if(!p)return;
  $('#paper').value='__custom__';$('#custom-width').value=p.width;$('#custom-height').value=p.height;$('#custom-unit').value=p.unit||'mm';updatePaperUI();
});

syncConditionalFields();
loadDevices();health();loadPresets();
