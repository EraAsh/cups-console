-- Run from the repository root using Lua or Fengari.
module=function() end
local urls={}
function entry(path,handler,title) urls[path[#path]]=handler;return {} end
alias=function(...) return true end
template=function(path) return path end
cbi=template
call=template
dofile('openwrt/luci/luasrc/controller/cups-console.lua')
index()
for _,v in ipairs({'status','printers','scanners','jobs','settings','api'}) do assert(urls[v],v) end
local fields={}
Map=function()return {section=function()return {option=function(_,_,key) fields[key]={};return fields[key] end}end}end
dofile('openwrt/luci/luasrc/model/cbi/cups-console.lua')
assert(fields.token.password and fields.listen and fields.port and fields.enable_scan and fields.data_dir)
assert(not fields.token.validate(nil,'short'))
assert(not fields.data_dir.validate(nil,'/../root'))
print('LuCI route and CBI contracts OK')
