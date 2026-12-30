const $=s=>document.querySelector(s);
const $$=s=>[...document.querySelectorAll(s)];
const state={session:null,caps:null,corners:{front:null,back:null},uploaded:{front:false,back:false},scanners:[]};
const AUTH=()=>`Bearer ${localStorage.getItem('cups-api-token')||''}`;

function msg(t){$('#message').textContent=t}
async function api(path,options={}){
  options.headers={...(options.headers||{}),Authorization:AUTH()};
  const r=await fetch('/api/v1'+path,options);
  const data=await r.json().catch(()=>({error:'服务返回了无效响应'}));
  if(!r.ok)throw new Error(data.error||`请求失败 ${r.status}`);
  return data;
}
function esc(v){return String(v??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))}

async function ensureSession(force){
  if(state.session&&!force)return state.session;
  const d=await api('/idcards',{method:'POST'});
  state.session=d.session;$('#session-status').textContent=`临时会话 ${d.session.id.slice(0,8)}… 有效至 ${new Date(d.session.expires_at).toLocaleTimeString()}`;
  return state.session;
}

async function loadDevices(){
  try{
    const d=await api('/devices');const sel=$('#printer');const keep=sel.value;
    sel.innerHTML='<option value="">选择打印机</option>'+d.devices.map(x=>`<option value="${esc(x.name)}">${esc(x.name)}</option>`).join('');
    if(keep&&[...sel.options].some(o=>o.value===keep))sel.value=keep;
    else if(d.devices.length)sel.value=d.devices[0].name;
    if(sel.value)loadCaps();
  }catch(e){$('#session-status').textContent=e.message}
}

async function loadScanners(){
  try{const d=await api('/scanners');state.scanners=d.scanners||[];const ok=state.scanners.filter(x=>x.online);
    $('#scan-scanner').innerHTML=ok.length?ok.map(s=>`<option value="${esc(s.id)}">${esc(s.name)}</option>`).join(''):'<option value="">未发现扫描仪</option>';
  }catch(e){$('#scan-scanner').innerHTML='<option value="">扫描仪不可用</option>'}
}
async function scanSide(side){
  const scanner=$('#scan-scanner').value;if(!scanner){msg('未发现可用的扫描仪');return}
  msg('正在扫描…');
  try{
    if(!state.session)await ensureSession();
    const d=await api(`/idcards/${state.session.id}/${side}/scan`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({scanner,resolution:300,mode:'color'})});
    state.uploaded[side]=true;state.corners[side]=d.state.corners||null;
    await refreshSideImage(side);showWarnings(side,d.state.warnings||[]);
    msg(side==='front'?'正面已扫描，请翻面后扫描反面':'反面已扫描，可生成预览并打印');
  }catch(e){msg(e.message)}
}
async function loadCaps(){
  const n=$('#printer').value;if(!n)return;
  try{
    const d=await api(`/printers/${encodeURIComponent(n)}/capabilities`);state.caps=d.capabilities;
    const ps=d.capabilities.paper_sizes||[];
    $('#paper').innerHTML='<option value="">设备默认(A4)</option>'+ps.map(p=>`<option value="${esc(p.raw_name||p.name)}">${esc(p.name)}${p.width_mm?` · ${Math.round(p.width_mm)}×${Math.round(p.height_mm)} mm`:''}</option>`).join('');
    $('#capability-status').textContent=`状态：${d.capabilities.state||'unknown'}；能力来源：${d.capabilities.source||'unknown'}${d.capabilities.color_supported===true?'；支持彩色':''}`;
    $$('.side-card').forEach(card=>{card.querySelector('.adj[data-k="brightness"]')});
  }catch(e){$('#capability-status').textContent='能力加载失败：'+e.message}
}

async function refreshSideImage(side){
  try{
    const r=await fetch(`/api/v1/idcards/${state.session.id}/${side}/preview?t=${Date.now()}`,{headers:{Authorization:AUTH()}});
    if(!r.ok)throw new Error('加载预览失败');
    const blob=await r.blob();
    const img=$('#img-'+side);
    if(img.dataset.url)URL.revokeObjectURL(img.dataset.url);
    img.dataset.url=URL.createObjectURL(blob);
    img.src=img.dataset.url;
    img.onload=()=>{ $('#stage-'+side).classList.add('show'); placeCorners(side); };
  }catch(e){
    $('#stage-'+side).classList.remove('show');
  }
}

function placeCorners(side){
  const stage=$('#stage-'+side),img=$('#img-'+side);
  const pts=state.corners[side];
  stage.querySelectorAll('.corner').forEach(el=>{
    if(!pts){el.style.display='none';return}
    el.style.display='block';
    el.style.left=(pts[+el.dataset.i][0]/img.naturalWidth*100)+'%';
    el.style.top=(pts[+el.dataset.i][1]/img.naturalHeight*100)+'%';
  });
}

function bindCornerDrag(){
  $$('.side-card').forEach(card=>{
    const side=card.dataset.side;
    card.querySelectorAll('.corner').forEach(dot=>{
      dot.addEventListener('pointerdown',ev=>{
        ev.preventDefault();dot.setPointerCapture(ev.pointerId);
        const move=e=>{
          const img=$('#img-'+side),rect=img.getBoundingClientRect();
          const x=Math.max(0,Math.min(img.naturalWidth,(e.clientX-rect.left)/rect.width*img.naturalWidth));
          const y=Math.max(0,Math.min(img.naturalHeight,(e.clientY-rect.top)/rect.height*img.naturalHeight));
          state.corners[side][+dot.dataset.i]=[Math.round(x),Math.round(y)];
          placeCorners(side);
        };
        const up=async e=>{
          dot.removeEventListener('pointermove',move);dot.removeEventListener('pointerup',up);
          try{
            const r=await api(`/idcards/${state.session.id}/${side}/corners`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({points:state.corners[side].map(([x,y])=>[x,y])})});
            state.corners[side]=r.state.corners;await refreshSideImage(side);
            showWarnings(side,r.state.warnings||[]);
          }catch(err){msg(err.message)}
        };
        dot.addEventListener('pointermove',move);dot.addEventListener('pointerup',up);
      });
    });
  });
}

function showWarnings(side,warnings){
  const box=$('#warn-'+side);
  if(!warnings||!warnings.length){box.innerHTML='<div class="ok">识别正常</div>';return}
  box.innerHTML=warnings.map(w=>`<div class="warn">${esc(w.message)}</div>`).join('');
}

async function uploadSide(side,file){
  if(!file)return;
  if(!/^image\/(jpeg|png|webp)$/.test(file.type)){msg('仅支持 JPG、PNG、WEBP 图片');return}
  msg('上传中…');
  try{
    await ensureSession();
    const fd=new FormData();fd.append('file',file);
    const d=await api(`/idcards/${state.session.id}/${side}/image`,{method:'POST',body:fd});
    state.uploaded[side]=true;
    state.corners[side]=d.state.corners||null;
    await refreshSideImage(side);
    showWarnings(side,d.state.warnings||[]);
    msg(`${side==='front'?'正面':'反面'}已上传`);
    $('#layout-preview').classList.add('hidden');
  }catch(e){msg(e.message)}
}

async function sendAction(card,action){
  const side=card.dataset.side;
  if(!state.session){msg('尚未建立会话');return}
  try{
    if(action==='detect'){
      const d=await api(`/idcards/${state.session.id}/${side}/detect`,{method:'POST'});
      state.corners[side]=d.state.corners||null;showWarnings(side,d.state.warnings||[]);await refreshSideImage(side);msg('已重新识别');
    }else if(action==='reset'){
      const d=await api(`/idcards/${state.session.id}/${side}/reset`,{method:'POST'});
      card.querySelectorAll('.adj').forEach(el=>{el.type==='checkbox'?el.checked=false:el.value=el.dataset.k==='scale'||el.dataset.k==='brightness'||el.dataset.k==='contrast'?'1':el.dataset.k==='rotate'?'0':'0'});
      await refreshSideImage(side);msg('已恢复');
    }else if(action==='scan'){
      await scanSide(side);
    }else if(action==='delete-side'){
      // 删除该面：重新建立会话保持其它面不便做，直接提示重新上传
      msg('删除该面请重新上传覆盖，或点击“立即删除临时文件”');
    }else if(action==='adjust'){
      const adj={rotate:Number(card.querySelector('.adj[data-k="rotate"]').value),angle:Number(card.querySelector('.adj[data-k="angle"]').value),scale:Number(card.querySelector('.adj[data-k="scale"]').value),brightness:Number(card.querySelector('.adj[data-k="brightness"]').value),contrast:Number(card.querySelector('.adj[data-k="contrast"]').value),sharpen:Number(card.querySelector('.adj[data-k="sharpen"]').value),gray:card.querySelector('.adj[data-k="gray"]').checked};
      await api(`/idcards/${state.session.id}/${side}/adjust`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(adj)});
      await refreshSideImage(side);msg('已应用调节');
    }
  }catch(e){msg(e.message)}
}

function collectLayout(){
  const layout={
    paper:$('#paper').value,
    orientation:$('#orientation').value,
    arrangement:$('#arrangement').value,
    copies_per_page:Number($('#copies-page').value),
    card_scale:$('#card-scale').value,
    gap_mm:Number($('#gap-mm').value),
    margin_mm:Number($('#margin-mm').value),
    border:$('#border').checked,rounded:$('#rounded').checked,crop_marks:$('#crop-marks').checked,labels:$('#labels').checked,
    offset_x_mm:Number($('#offset-x').value),offset_y_mm:Number($('#offset-y').value),
  };
  if(layout.card_scale==='custom')layout.card_scale_percent=Number($('#card-scale-percent').value);
  const tpl=$('#wm-template').value;
  const text=tpl&&tpl!=='__custom'?tpl:$('#wm-text').value.trim();
  if(tpl&&text)layout.watermark={text,position:$('#wm-position').value,angle:Number($('#wm-angle').value),opacity:Number($('#wm-opacity').value),font_size:Number($('#wm-size').value)};
  return layout;
}

async function makePreview(){
  const printer=$('#printer').value;if(!printer){msg('请选择打印机');return}
  msg('正在生成排版预览…');
  try{
    const d=await api(`/idcards/${state.session.id}/layout`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({printer,layout:collectLayout()})});
    const l=d.layout||{};
    $('#layout-info').textContent=`页面 ${l.page_w_mm}×${l.page_h_mm} mm · 卡片 ${l.card_w_mm}×${l.card_h_mm} mm · ${l.pages||1} 页 · ${l.dpi||300} dpi`;
    const r=await fetch(`/api/v1/idcards/${state.session.id}/layout-preview?t=${Date.now()}`,{headers:{Authorization:AUTH()}});
    if(!r.ok)throw new Error('排版预览加载失败');
    const blob=await r.blob();
    const img=$('#layout-preview');if(img.dataset.url)URL.revokeObjectURL(img.dataset.url);
    img.dataset.url=URL.createObjectURL(blob);img.src=img.dataset.url;img.classList.remove('hidden');
    msg('排版预览已更新');
  }catch(e){msg(e.message)}
}

async function doPrint(){
  const printer=$('#printer').value;if(!printer){msg('请选择打印机');return}
  if(!confirm('确认打印证件？提交后临时证件文件会被删除。'))return;
  msg('正在提交打印…');
  try{
    const d=await api(`/idcards/${state.session.id}/print`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({printer,color:'monochrome',layout:collectLayout()})});
    msg(`任务 ${d.job.id.slice(0,8)} 已提交，临时证件文件已删除，请勿重复提交`);
    state.session=null;$('#session-status').textContent='会话已清理';$$('.stage').forEach(s=>s.classList.remove('show'));
    $('#layout-preview').classList.add('hidden');
    await ensureSession();
  }catch(e){msg(e.message)}
}

$('#token').value=localStorage.getItem('cups-api-token')||'';
$('#save-token').onclick=()=>{localStorage.setItem('cups-api-token',$('#token').value.trim());loadDevices();ensureSession(true).catch(e=>msg(e.message))};
$('#printer').onchange=loadCaps;
$('#card-scale').onchange=()=>{$('#card-scale-percent').disabled=$('#card-scale').value!=='custom'};
$('#wm-template').onchange=()=>{const v=$('#wm-template').value;if(v&&v!=='__custom')$('#wm-text').value=v;else if(v==='__custom')$('#wm-text').focus()};

$$('.drop').forEach(el=>{
  const side=el.closest('.side-card').dataset.side;
  ['dragover','dragenter'].forEach(ev=>el.addEventListener(ev,e=>{e.preventDefault();el.classList.add('drag')}));
  ['dragleave','drop'].forEach(ev=>el.addEventListener(ev,e=>{e.preventDefault();el.classList.remove('drag')}));
  el.addEventListener('drop',e=>{const f=e.dataTransfer.files[0];uploadSide(side,f)});
});
$('#file-front').addEventListener('change',e=>uploadSide('front',e.target.files[0]));
$('#file-back').addEventListener('change',e=>uploadSide('back',e.target.files[0]));
$$('.send').forEach(btn=>btn.addEventListener('click',()=>sendAction(btn.closest('.side-card'),btn.dataset.action)));
$('#make-preview').onclick=makePreview;
$('#do-print').onclick=doPrint;
$('#delete-session').onclick=async()=>{
  if(!state.session){msg('没有可删除的临时文件');return}
  try{await api(`/idcards/${state.session.id}`,{method:'DELETE'});msg('临时证件文件已删除');state.session=null;state.uploaded={front:false,back:false};$$('.stage').forEach(s=>s.classList.remove('show'));$('#layout-preview').classList.add('hidden');await ensureSession(true)}catch(e){msg(e.message)}
};

bindCornerDrag();
loadScanners();
loadDevices();
$('#wm-position').addEventListener('change',()=>{const v=$('#wm-position').value;if(v==='center')msg('提示：居中水印可能遮挡姓名、照片或号码，建议选择“卡片外”');else msg('')});
ensureSession().catch(e=>{ $('#session-status').textContent='初始化失败：'+e.message; });
