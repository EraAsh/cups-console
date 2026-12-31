module("luci.controller.cups-console",package.seeall)
function index()
 local root={"admin","services","cups-console"}
 entry(root,alias("admin","services","cups-console","status"),"CUPS 轻量版",45).dependent=false
 local labels={status="状态",printers="打印机",scanners="扫描仪",jobs="任务"}
 for _,page in ipairs({"status","printers","scanners","jobs"}) do
  entry({"admin","services","cups-console",page},template("cups-console/"..page),labels[page]).leaf=true
 end
 entry({"admin","services","cups-console","settings"},cbi("cups-console"),"设置").leaf=true
 entry({"admin","services","cups-console","api"},call("api")).leaf=true
end
function api()
 local http=require "luci.http"
 local paths={status="health",printers="devices",scanners="scanners",jobs="print-jobs"}
 local path=paths[http.formvalue("what") or ""]
 if not path then http.status(400,"Bad Request");return end
 local data=require("luci.sys").exec("/usr/libexec/cups-console-query "..path)
 http.header("Cache-Control","no-store")
 http.prepare_content("application/json")
 http.write(data and #data>0 and data or '{"error":"服务未连接，请检查配置"}')
end
