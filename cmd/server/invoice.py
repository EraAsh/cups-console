"""Private raster layout worker. No user data on stderr or in filenames."""
import io,json,math,os,posixpath,re,resource,subprocess,sys,zipfile
from xml.etree import ElementTree as ET
from PIL import Image,ImageDraw,ImageFont,ImageOps

DPI=240
Image.MAX_IMAGE_PIXELS=24000000

def require(ok):
    if not ok:
        raise ValueError('unsupported document')

def trim(im):
    box=im.point(lambda p:255 if p<239 else 0).getbbox()
    require(box)
    a,b,c,d=box
    return im.crop((max(0,a-4),max(0,b-4),min(im.width,c+4),min(im.height,d+4)))

def gray(im):
    require(im.width*im.height<=24000000)
    im=ImageOps.exif_transpose(im).convert('RGBA')
    bg=Image.new('L',im.size,255)
    bg.paste(im.convert('L'),mask=im.getchannel('A'))
    return bg

def mm(v):return round(float(v)*DPI/25.4)

def ofd(file):
    # Strict subset: simple text and embedded image invoices. Do not extract zip paths.
    with zipfile.ZipFile(file) as z:
        require(len(z.infolist())<=500 and sum(i.file_size for i in z.infolist())<=32000000)
        def xml(path):
            raw=z.read(path)
            require(len(raw)<3000000 and b'<!' not in raw and b'\x00' not in raw)
            root=ET.fromstring(raw)
            for el in root.iter():el.tag=el.tag.split('}')[-1]
            return root
        def rel(path,name):return posixpath.normpath(posixpath.join(posixpath.dirname(path),name)).lstrip('/')
        root=xml('OFD.xml');require(len(root.findall('.//DocRoot'))==1 and root.find('.//Signatures') is None)
        docpath=root.findtext('.//DocRoot').strip().lstrip('/');doc=xml(docpath)
        require(doc.find('.//Annotations') is None)
        media={}
        for ref in doc.findall('.//DocumentRes')+doc.findall('.//PublicRes'):
            path=rel(docpath,ref.text);res=xml(path)
            for m in res.iter('MultiMedia'):
                media[m.get('ID')]=rel(path,posixpath.join(res.get('BaseLoc',''),m.findtext('MediaFile')))
        for item in doc.findall('./Pages/Page'):
            page=xml(rel(docpath,item.get('BaseLoc')))
            require(not any(e.tag in ('Template','PathObject','CompositeObject','CGTransform','Clips') for e in page.iter()))
            x,y,w,h=map(mm,(page.findtext('.//PhysicalBox') or doc.findtext('.//PhysicalBox')).split())
            require(x==y==0 and 0<w<=4500 and 0<h<=4500)
            im=Image.new('L',(w,h),255);draw=ImageDraw.Draw(im)
            for obj in page.iter():
                if obj.tag not in ('TextObject','ImageObject'):continue
                x,y,a,b=map(mm,obj.get('Boundary').split());require(0<a<=4500 and 0<b<=4500)
                if obj.tag=='ImageObject':
                    with Image.open(io.BytesIO(z.read(media[obj.get('ResourceID')])),formats=['JPEG','PNG']) as src:im.paste(gray(src).resize((a,b)),(x,y))
                else:
                    size=mm(obj.get('Size'));require(1<=size<=500 and not obj.get('CTM'))
                    font=ImageFont.truetype('/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc',size)
                    for code in obj.iter('TextCode'):
                        require(not code.get('DeltaY'));txt=code.text or '';require(len(txt)<4000)
                        px=x+mm(code.get('X',0));py=y+mm(code.get('Y',0));steps=code.get('DeltaX','').split()
                        if not steps:draw.text((px,py),txt,font=font,fill=0,anchor='ls');continue
                        delta=[];it=iter(steps)
                        for v in it:
                            if v=='g':
                                n=int(next(it));require(0<n<=4000 and len(delta)+n<=4000);delta.extend([mm(next(it))]*n)
                            else:delta.append(mm(v))
                        require(len(delta)>=len(txt)-1)
                        for i,char in enumerate(txt):
                            draw.text((px,py),char,font=font,fill=0,anchor='ls');px+=delta[i] if i<len(delta) else 0
            yield im

def read(file):
    if file.endswith('.ofd'):yield from ofd(file)
    elif file.endswith('.pdf'):
        info=subprocess.check_output(['pdfinfo',file],timeout=4,stderr=subprocess.DEVNULL)
        pages=int(re.search(rb'Pages:\s+(\d+)',info)[1]);require(0<pages<=10)
        for i in range(1,pages+1):
            subprocess.run(['pdftoppm','-gray','-scale-to','2600','-singlefile','-f',str(i),'-l',str(i),file,'render'],check=True,timeout=6,stderr=subprocess.DEVNULL)
            with Image.open('render.pgm') as im:yield im.copy()
    else:
        with Image.open(file,formats=['JPEG','PNG','WEBP']) as im:yield gray(im)

def compose(options,files):
    w,h=map(mm,(210,297) if options['paper']=='A4' else (148,210))
    if options['landscape']:w,h=h,w
    n=options['n_up'];cols=n if w>h else 1;rows=n//cols
    margin=mm(options['margin']);cw=(w-2*margin)//cols;ch=(h-2*margin)//rows
    sheets=[];texts=[];count=0
    for file in files:
        before=count
        for raw in read(file):
            require(count<10);image=trim(raw);slot=count%n
            if not slot:sheets.append(Image.new('L',(w,h),255))
            if options.get('ocr'):
                image.save('ocr.png');texts.append(subprocess.check_output(['tesseract','ocr.png','stdout','-l','chi_sim+eng'],timeout=14,stderr=subprocess.DEVNULL).decode()[:12000])
            scale=min((cw-16)/image.width,(ch-16)/image.height)*options['scale']/100
            image=image.resize((max(1,round(image.width*scale)),max(1,round(image.height*scale))),Image.Resampling.LANCZOS)
            x=margin+slot%cols*cw;y=margin+slot//cols*ch
            if options['center']:x+=(cw-image.width)//2;y+=(ch-image.height)//2
            sheets[-1].paste(image,(x,y));count+=1
        require(count>before)
    return sheets,texts

if __name__=='__main__':
    os.umask(0o077);resource.setrlimit(resource.RLIMIT_AS,(768<<20,768<<20));resource.setrlimit(resource.RLIMIT_FSIZE,(40<<20,40<<20))
    pages,text=compose(json.loads(sys.argv[1]),sys.argv[2:])
    pages[0].save('result.pdf',resolution=DPI,quality=95,save_all=True,append_images=pages[1:])
    print(json.dumps(dict(pages=len(pages),text='\n'.join(text))))
