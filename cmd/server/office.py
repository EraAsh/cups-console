"""Private, noninteractive LibreOffice conversion. No document output on stdio."""
import json,os,resource,secrets,subprocess,sys,time
from pathlib import Path
import uno
from com.sun.star.beans import PropertyValue

def props(**values):
    return tuple(PropertyValue(k,0,v,0) for k,v in values.items())

def configure(doc,settings):
    area=settings['Area']
    sheets=doc.Sheets
    for i in range(sheets.Count):
        sheet=sheets.getByIndex(i)
        if area:
            if i:
                sheet.IsVisible=False
                continue
            sheet.IsVisible=True
            sheet.setPrintAreas((sheet.getCellRangeByName(area).RangeAddress,))
        style=doc.StyleFamilies.getByName('PageStyles').getByName(sheet.PageStyle)
        if settings['Direction']:
            landscape=settings['Direction']=='landscape'
            a,b=sorted((style.Width,style.Height))
            style.IsLandscape=landscape
            style.Width,style.Height=(b,a) if landscape else (a,b)
        if settings['Fit']:
            style.ScaleToPagesX=1
            style.ScaleToPagesY=1

os.umask(0o077)
resource.setrlimit(resource.RLIMIT_FSIZE,(64<<20,64<<20))
resource.setrlimit(resource.RLIMIT_CPU,(40,45))
ext=sys.argv[1];source=Path('input.'+ext).resolve();opts=json.loads(sys.argv[2])
if len(ext)==3:
    import olefile
    with olefile.OleFileIO(str(source)) as ole:
        stream={'xls':'Workbook','doc':'WordDocument','ppt':'PowerPoint Document'}[ext]
        if not ole.exists(stream) or any('vba' in p.lower() for item in ole.listdir() for p in item):sys.exit(2)
kind={'do':'writer','xl':'calc','pp':'impress'}[ext[:2]]
pipe='pipe,name=cc'+secrets.token_hex(16)+';urp;'
proc=subprocess.Popen(['soffice','--headless','--nologo','--nodefault','--norestore','--nofirststartwizard','-env:UserInstallation='+Path('profile').resolve().as_uri(),'--accept='+pipe+'StarOffice.ComponentContext'],stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
try:
    local=uno.getComponentContext()
    resolver=local.ServiceManager.createInstanceWithContext('com.sun.star.bridge.UnoUrlResolver',local)
    for _ in range(150):
        try:
            ctx=resolver.resolve('uno:'+pipe+'StarOffice.ComponentContext');break
        except Exception:time.sleep(.1)
    else:sys.exit(3)
    desk=ctx.ServiceManager.createInstanceWithContext('com.sun.star.frame.Desktop',ctx)
    try:
        doc=desk.loadComponentFromURL(source.as_uri(),'_blank',0,props(Hidden=True,ReadOnly=True,Silent=True,MacroExecutionMode=0,UpdateDocMode=0))
        service={'calc':'sheet.SpreadsheetDocument','writer':'text.TextDocument','impress':'presentation.PresentationDocument'}[kind]
        if not doc or not doc.supportsService('com.sun.star.'+service):sys.exit(4)
        try:
            if kind=='calc':configure(doc,opts)
            doc.storeToURL(Path('output.pdf').resolve().as_uri(),props(FilterName=kind+'_pdf_Export',Overwrite=True))
        finally:doc.close(True)
    finally:desk.terminate()
finally:
    try:proc.wait(timeout=3)
    except subprocess.TimeoutExpired:proc.terminate();proc.wait(timeout=3)
