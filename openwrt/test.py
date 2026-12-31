"""Test procd argument translation, opkg upgrade overlay and amd64 service without hardware."""
from pathlib import Path
import subprocess as sp, tempfile, os, time, json, tarfile, urllib.request as u, socket, re
src=Path(__file__).resolve().parent
init=src/'root/etc/init.d/cupsconsole'
sp.run(['sh','-n',init],check=True)
sp.run(['sh','-n',src/'root/usr/libexec/cups-console-query'],check=True)
config=(src/'root/etc/config/cups-console').read_text()
args=dict(re.findall(r"option (\w+) '([^']*)'",config))
assert args['listen']=='127.0.0.1' and args['port']=='18767'
mock=r"""
config_load(){ :; }
config_get(){ eval "$1=\${$3}"; }
config_get_bool(){ config_get "$@"; }
procd_open_instance(){ :; }
procd_close_instance(){ :; }
procd_set_param(){ echo "$@"; }
. "$1"
start_service
"""
with tempfile.TemporaryDirectory() as t:
    tmp=Path(t);data=tmp/'data';args['data_dir']=str(data)
    for port,ok in [('18767',True),('0',False),('70000',False),('bad',False)]:
        res=sp.run(['sh','-c',mock,'sh',init],env=dict(os.environ,**{**args,'port':port}),capture_output=True,text=True)
        assert (res.returncode==0)==ok
        if ok: assert '127.0.0.1:18767' in res.stdout and str(data) in res.stdout and 'CUPS_LITE_SCAN=0' in res.stdout
    print('UCI/procd translation OK')
    pkg=next((src.parent/'dist/openwrt').glob('*1.0.0-3_x86_64.ipk'))
    def install():
        with tarfile.open(pkg) as f:
            with tarfile.open(fileobj=f.extractfile('./control.tar.gz')) as ctrl:
                conf=ctrl.extractfile('./conffiles').read().decode().splitlines()
                assert conf==['/etc/config/cups-console']
            with tarfile.open(fileobj=f.extractfile('./data.tar.gz')) as arc:
                for item in arc:
                    if '/'+item.name.removeprefix('./') in conf and (tmp/item.name).exists():continue
                    arc.extract(item,tmp,filter='data')
    install();configfile=tmp/'etc/config/cups-console';configfile.write_text(config+'# customized\n')
    (data/'jobs.json').write_text(json.dumps([dict(id='a'*32,status='completed',filename='sample.pdf')]))
    with socket.socket() as sk:sk.bind(('127.0.0.1',0));port=sk.getsockname()[1]
    for i in range(2):
        env=dict(os.environ,PATH=t,CUPS_CONSOLE_DATA_DIR=str(data),CUPS_CONSOLE_ADDR=f'127.0.0.1:{port}',CUPS_CONSOLE_API_TOKEN='')
        p=sp.Popen([tmp/'usr/sbin/cups-console-lite'],env=env,stderr=sp.DEVNULL)
        try:
            base=f'http://127.0.0.1:{port}/api/v1/'
            for _ in range(60):
                try:u.urlopen(base+'health',timeout=1).read();break
                except OSError:time.sleep(.1)
            if not i:key=(data/'api-token').read_text().strip()
            def call(path,method='GET',body=None):return json.load(u.urlopen(u.Request(base+path,method=method,data=body,headers={'X-API-Token':key})))
            assert not call('profile')['office'] and call('print-jobs')['jobs'][0]['filename']=='sample.pdf'
            if not i:call('presets/test','PUT',b'{"copies":2}')
            assert call('presets')['presets'][0]['options']['copies']==2 and configfile.read_text().endswith('# customized\n')
            for _ in range(30):call('print-jobs')
            print('VmHWM KiB',re.search(r'VmHWM:\s+(\d+)',Path(f'/proc/{p.pid}/status').read_text())[1])
        finally:p.terminate();p.wait(5)
        if not i:install()
print('upgrade simulation OK')
