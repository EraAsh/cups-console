#!/usr/bin/env python3
"""Build ar/deb IPKs from prebuilt lite binaries; no network or root."""
from pathlib import Path
import subprocess, tempfile, shutil
root=Path(__file__).resolve().parent.parent
out=root/'dist'/'openwrt'; out.mkdir(parents=True,exist_ok=True)
meta={'amd64':('x86-64','x86_64'),'arm64':('aarch64_cortex-a53','aarch64_generic'),'armv7':('arm_cortex-a7','arm_cortex-a7'),'mipsle':('mipsel_24kc','mipsel_24kc')}
for arch,(ipkarch,goarch) in meta.items():
    with tempfile.TemporaryDirectory() as d:
        p=Path(d)/'pkg'; (p/'DEBIAN').mkdir(parents=True)
        for sub in ['usr/sbin','etc/cups-console','etc/init.d','etc/config','www','usr/share/rpcd/luci/static','usr/share/rpcd/luci/luasrc/view/cups-console','usr/share/rpcd/luci/luasrc/controller','usr/share/rpcd/luci/luasrc/model/cbi']:
            (p/sub).mkdir(parents=True,exist_ok=True)
        shutil.copy2(root/'openwrt/files'/('cups-console-'+arch),p/'usr/sbin/cups-console-lite')
        (p/'usr/sbin/cups-console-lite').chmod(0o755)
        shutil.copy2(root/'cmd/server/lite.html',p/'usr/share/rpcd/luci/static/lite.html')
        shutil.copytree(root/'openwrt/luci',p/'usr/share/rpcd/luci',dirs_exist_ok=True)
        shutil.copy2(root/'openwrt/root/etc/init.d/cupsconsole',p/'etc/init.d/cupsconsole')
        (p/'etc/init.d/cupsconsole').chmod(0o755)
        shutil.copy2(root/'openwrt/root/etc/config/cups-console',p/'etc/config/cups-console')
        (p/'www/index.html').symlink_to('/usr/share/rpcd/luci/static/lite.html')
        (p/'www/console.html').symlink_to('/usr/share/rpcd/luci/static/lite.html')
        for f in ['api-token','jobs.json','presets.json','paper-presets.json']:
            (p/'etc/cups-console'/f).write_text(''); (p/'etc/cups-console'/f).chmod(0o600)
        size=sum(x.stat().st_size for x in p.rglob('*') if x.is_file())
        (p/'DEBIAN/control').write_text(f"""Package: cups-console-lite
Version: 1.0.0-1
Architecture: {ipkarch}
Maintainer: cups-console
License: MIT
Installed-Size: {(size+1023)//1024}
Depends: cups-client, curl
Section: utils
Description: CUPS lightweight print console ({arch})
""")
        (p/'DEBIAN/conffiles').write_text('/etc/cups-console/api-token\n/etc/config/cups-console\n')
        (p/'DEBIAN/postinst').write_text('#!/bin/sh\nif [ ! -s /etc/cups-console/api-token ]; then umask 077; head -c 24 /dev/urandom | od -An -tx1 | tr -d " \\n" > /etc/cups-console/api-token; fi\nexit 0\n')
        (p/'DEBIAN/postinst').chmod(0o755)
        ipk=out/f'cups-console-lite_1.0.0-1_{ipkarch}.ipk'
        subprocess.run(['dpkg-deb','--root-owner-group','-Zgzip','--build',str(p),str(ipk)],check=True)
        print(ipk.name,ipk.stat().st_size)
