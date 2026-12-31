module("luci.controller.cups-console",package.seeall)
function index()
 local root={"admin","services","cups-console"}
 entry(root,alias("admin","services","cups-console","status"),"CUPS 轻量版",45).dependent=false
 for _,page in ipairs({"status","printers","scanners","jobs"}) do
  entry({"admin","services","cups-console",page},template("cups-console/"..page),page).leaf=true
 end
 entry({"admin","services","cups-console","settings"},cbi("cups-console"),"设置").leaf=true
 entry({"admin","services","cups-console","api"},call("api")).leaf=true
end
function api()
 local f=io.open("/etc/cups-console/api-token","r");local token=f and f:read("*l") or "";if f then f:close() end
 local ip=luci.sys.exec("uci -q get cups-console.main.listen"):gsub("%s+","")
 local port=luci.sys.exec("uci -q get cups-console.main.port"):gsub("%s+","")
 local what=luci.http.formvalue("what") or "profile"
 local paths={profile="profile",status="health",printers="devices",scanners="scanners",jobs="print-jobs"}
 local path=paths[what];if not path then luci.http.status(400,"Bad Request");return end
 local info=luci.sys.exec("curl -sS --max-time 5 -H 'X-API-Token: "..token.."' http://"..ip..":"..port.."/api/v1/"..path)
 luci.http.prepare_content("application/json");luci.http.write(info or "{}")
end
