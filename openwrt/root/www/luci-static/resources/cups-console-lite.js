(async()=>{
 const out=document.getElementById('cups-lite'),{page,url}=out.dataset
 try{
  const r=await fetch(url+'?what='+page,{cache:'no-store'}),d=await r.json()
  if(d.error)throw Error(d.error)
  const status={queued:'排队中',printing:'打印中',completed:'已完成',paused:'暂停',failed:'失败',cancelled:'已取消'}
  const lines={status:[d.status==='ok'?'服务在线':'服务异常',d.cups_available?'CUPS 客户端已安装':'缺少 CUPS 客户端','扫描需要 SANE；不支持 Office、OCR、自动识别证件边缘。'],printers:(d.devices||[]).map(v=>v.name),scanners:d.scanners||[],jobs:(d.jobs||[]).map(v=>v.filename+' · '+(status[v.status]||'未知'))}[page]
  out.replaceChildren();for(const text of lines.length?lines:['暂无记录']){const p=document.createElement('p');p.textContent=text;out.append(p)}
 }catch(e){out.textContent='读取失败：'+e.message}
})()
