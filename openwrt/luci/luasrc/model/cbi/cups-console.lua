local m=Map("cups-console","CUPS 轻量打印","端口和访问密钥修改后需重启服务。")
local s=m:section(NamedSection,"main","server","服务")
o=s:option(Value,"listen","监听地址");o.datatype="ipaddr";o.rmempty=false
o=s:option(Value,"port","端口");o.datatype="port";o:default("18767")
o=s:option(Value,"token","访问密钥");o.password=true;o.rmempty=false;o:value("",translate("须手动设置至少 16 位随机值"))
o=s:option(Flag,"enable_scan","启用扫描仪（需安装 SANE 后端）")
return m
