import unittest,tempfile,os
from PIL import Image,ImageDraw
from invoice import trim,compose,mm
class Layout(unittest.TestCase):
 def test_crop_two_up(self):
  im=Image.new('L',(400,300),255);ImageDraw.Draw(im).rectangle((50,50,349,249),fill=10)
  self.assertEqual(trim(im).size,(308,208))
  with tempfile.TemporaryDirectory() as folder:
   path=os.path.join(folder,'example.png');im.save(path)
   for landscape in [False,True]:
    sheets,text=compose(dict(n_up=2,paper='A4',center=True,scale=90,margin=6,landscape=landscape),[path]*3)
    self.assertEqual(len(sheets),2);self.assertFalse(text)
    a,b=sheets;self.assertEqual(a.width,mm(297 if landscape else 210));p=(3*a.width//4,a.height//2) if landscape else (a.width//2,3*a.height//4)
    self.assertLess(a.getpixel(p),50);self.assertEqual(b.getpixel(p),255)
