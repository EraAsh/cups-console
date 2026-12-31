"""Produce opkg tar IPKs and check the installed ELF, paths and modes."""
from pathlib import Path
from tempfile import TemporaryDirectory
import hashlib, shutil, tarfile, subprocess, struct

src = Path(__file__).resolve().parent
out = src.parent / 'dist/openwrt'
out.mkdir(parents=True, exist_ok=True)
arches = {'amd64': ('x86_64', 62), 'arm64': ('aarch64_generic', 183),
          'armv7': ('arm_cortex-a7', 40), 'mipsle': ('mipsel_24kc', 8)}

def pack(path, root, names):
    subprocess.run(['tar', '--format=gnu','--owner=0','--group=0','--numeric-owner',
                    '-czf', str(path), '-C', str(root), *names], check=True)

for arch,(target,machine) in arches.items():
    binary = src/'files'/('cups-console-'+arch)
    buf = binary.read_bytes()
    assert buf[:4]==b'\x7fELF' and buf[5]==1 and struct.unpack_from('<H',buf,18)[0]==machine
    assert buf[4]==(2 if machine in (62,183) else 1)
    with TemporaryDirectory() as t:
        tmp=Path(t); root=tmp/'root'; ctrl=tmp/'ctrl'; ctrl.mkdir()
        shutil.copytree(src/'root',root)
        shutil.copytree(src/'luci/luasrc',root/'usr/lib/lua/luci')
        exe=root/'usr/sbin/cups-console-lite';exe.parent.mkdir(exist_ok=True)
        shutil.copy2(binary,exe);exe.chmod(0o755)
        (root/'etc/config/cups-console').chmod(0o600)
        size=sum(p.stat().st_size for p in root.rglob('*') if p.is_file())
        (ctrl/'control').write_text(f'''Package: cups-console-lite
Version: 1.0.0-2
Architecture: {target}
Maintainer: cups-console
Depends: curl, luci-compat
Section: utils
Installed-Size: {size}
Description: Embedded CUPS console (requires lp and lpstat for printing)
''')
        (ctrl/'conffiles').write_text('/etc/config/cups-console\n')
        (tmp/'debian-binary').write_text('2.0\n')
        pack(tmp/'control.tar.gz',ctrl,['.']);pack(tmp/'data.tar.gz',root,['.'])
        dst=out/f'cups-console-lite_1.0.0-2_{target}.ipk'
        pack(dst,tmp,['./debian-binary','./control.tar.gz','./data.tar.gz'])
        with tarfile.open(dst) as ipk:
            with tarfile.open(fileobj=ipk.extractfile('./data.tar.gz')) as payload:
                assert payload.extractfile('./usr/sbin/cups-console-lite').read()==buf
                assert not any(x.endswith(('jobs.json','api-token','presets.json','www/index.html')) for x in payload.getnames())
                assert payload.getmember('./etc/init.d/cupsconsole').mode & 0o111
        print(arch,len(buf),dst.name,dst.stat().st_size,hashlib.sha256(dst.read_bytes()).hexdigest())
