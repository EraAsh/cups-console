local m=Map("cups-console","CUPS 轻量版","请使用可信内网地址。密钥留空时使用数据目录内首次生成的 api-token。")
local s=m:section(NamedSection,"main","server","设置")
local o=s:option(Flag,"enabled","启用服务");o.rmempty=false
o=s:option(Value,"listen","监听地址");o.datatype="ipaddr";o.rmempty=false
o=s:option(Value,"port","端口");o.datatype="port";o.rmempty=false
o=s:option(Value,"data_dir","持久数据目录");o.rmempty=false
function o.validate(self,v) if v and v:match("^/[%w_/-]+$") and not v:match("^/+$") then return v end return nil,"请填写专用绝对目录" end
o=s:option(Value,"token","访问密钥");o.password=true;o.rmempty=true
function o.validate(self,v) if v=="" or (#v>=16 and v:match("^[%w._~%-]+$")) then return v end return nil,"请使用至少16位字母、数字或 ._-~" end
o=s:option(Flag,"enable_scan","启用扫描（需要 SANE）");o.rmempty=false
return m
