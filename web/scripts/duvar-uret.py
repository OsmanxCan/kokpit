import numpy as np, sys
from PIL import Image
W,H=2400,1350
rng=np.random.default_rng
def lerp(a,b,t): return a+(b-a)*t
def col(*c): return np.array(c,np.float32)/255
def grad(stops, t):
    # stops: [(pos,color)], t: array -> (...,3)
    t=np.clip(t,0,1); out=np.zeros(t.shape+(3,),np.float32)
    for (p0,c0),(p1,c1) in zip(stops,stops[1:]):
        m=(t>=p0)&(t<=p1); k=((t-p0)/max(p1-p0,1e-6))[m][:,None]
        out[m]=c0+(c1-c0)*k
    return out
def fbm1(n, oct, seed, base=8):
    r=rng(seed); y=np.zeros(n,np.float32); amp=1; f=base; tot=0
    for _ in range(oct):
        pts=r.uniform(-1,1,f+2); x=np.linspace(0,f,n)
        i=x.astype(int); fr=x-i; fr=fr*fr*(3-2*fr)
        y+=amp*(pts[i]*(1-fr)+pts[i+1]*fr); tot+=amp; amp*=0.5; f*=2
    return y/tot
def fbm2(h,w,oct,seed,base=4):
    r=rng(seed); out=np.zeros((h,w),np.float32); amp=1; tot=0; f=base
    for _ in range(oct):
        g=r.uniform(0,1,(f,int(f*w/h)+1)).astype(np.float32)
        im=Image.fromarray((g*255).astype(np.uint8)).resize((w,h),Image.BICUBIC)
        out+=amp*np.asarray(im,np.float32)/255; tot+=amp; amp*=0.5; f*=2
    return out/tot
Y,X=np.mgrid[0:H,0:W].astype(np.float32); yn=Y/H; xn=X/W
def smooth(a,k):
    w=np.hanning(k); w/=w.sum(); return np.convolve(np.pad(a,k,mode='edge'),w,mode='same')[k:-k]
def ridge(seed, base, amp, oct=7, sharp=True, f=6):
    n=fbm1(W,min(oct,6),seed,f)
    if sharp: n=1-np.abs(n)*1.6
    return base - amp*smooth(n,9)
TEX=None
def layer(img, top, color, seed=0, light=None, haze=None, fogc=None):
    global TEX
    if TEX is None: TEX=fbm2(H,W,6,99,base=6)
    m=(yn>=top[None,:])
    c=np.broadcast_to(color,img.shape).astype(np.float32)
    if light is not None:
        depth=np.clip(yn-top[None,:],0,1)
        shade=(1+0.16*(TEX-0.5)*2)*(1-0.35*np.clip(depth*4,0,1))
        rim=np.exp(-(depth/0.004)**2)*0.18*abs(light)
        c=c*shade[...,None]+rim[...,None]
    if fogc is not None:
        base=top.max()
        f=np.clip((yn-base+0.05)/0.05,0,1)[...,None]*0.32
        c=c*(1-f)+fogc*f
    img[m]=c[m]
    return img
def glow(cx,cy,r,color,strength=1.0):
    d=np.sqrt(((X-cx*W)/W)**2+((Y-cy*H)/W)**2)
    return (np.exp(-(d/r)**2)*strength)[...,None]*color
def stars(img, n, seed, maxy=0.6):
    r=rng(seed); xs=r.integers(0,W,n); ys=(r.uniform(0,1,n)**1.6*maxy*H).astype(int)
    b=r.uniform(0.3,1,n)**2
    for x,y,v in zip(xs,ys,b):
        img[y,x]=np.maximum(img[y,x],v)
        if v>0.7:
            for dx,dy in ((1,0),(-1,0),(0,1),(0,-1)):
                if 0<=x+dx<W and 0<=y+dy<H: img[y+dy,x+dx]=np.maximum(img[y+dy,x+dx],v*0.4)
def reflect(img, horizon, darken=0.55, seed=3):
    hy=int(horizon*H); hh=H-hy
    src=img[max(0,hy-hh):hy][::-1]
    if src.shape[0]<hh: src=np.pad(src,((0,hh-src.shape[0]),(0,0),(0,0)),mode='edge')
    # yumuşak yansıma: dikeyde bulanıklaştır, satır satır hafif dalgalandır
    im=Image.fromarray((np.clip(src,0,1)*255).astype(np.uint8))
    im=im.resize((W//3,max(1,hh//10)),Image.BILINEAR).resize((W,hh),Image.BICUBIC)
    src=np.asarray(im,np.float32)/255
    yy=np.arange(hh,dtype=np.float32)
    sh=(np.sin(yy*0.5)*1+np.sin(yy*0.11+1)*1.5)*np.linspace(0.4,1.6,hh)
    xi=np.clip(np.arange(W)[None,:]+sh[:,None].astype(int),0,W-1)
    out=src[np.arange(hh)[:,None],xi]
    fade=np.linspace(0.85,0.45,hh)[:,None,None]*darken/0.55
    img[hy:]=out*fade
    lines=(0.5+0.5*np.sin(yy*np.linspace(0.6,0.15,hh)))**8*0.012
    img[hy:]+=lines[:,None,None]*np.linspace(1,0.3,hh)[:,None,None]
def clouds(img, seed, y0, y1, color, alpha, scale=3, thr=0.48):
    n=fbm2(H,W,6,seed,base=scale)
    m=np.clip((n-thr)*4,0,1)
    band=np.clip((yn-y0)/0.08,0,1)*np.clip((y1-yn)/0.12,0,1)
    a=(m*band*alpha)[...,None]
    c=color if np.ndim(color)==1 else color
    return img*(1-a)+c*a
def finish(img, name, vign=0.35, seed=9):
    d=np.sqrt((xn-0.5)**2+(yn-0.5)**2*1.4)
    img=img*(1-vign*np.clip(d-0.3,0,1)[...,None])
    img+=rng(seed).normal(0,0.007,img.shape).astype(np.float32)
    im=Image.fromarray((np.clip(img,0,1)**(1/1.0)*255).astype(np.uint8))
    im.save(f'public/duvar/{name}.jpg',quality=82,optimize=False,progressive=True)
    im.resize((480,270),Image.LANCZOS).save(f'public/duvar/{name}-k.jpg',quality=80)

def zirve():
    hz=0.62
    sky=grad([(0,col(38,52,110)),(0.25,col(96,86,160)),(0.45,col(214,128,140)),(0.56,col(250,170,110)),(0.62,col(255,214,150))], yn/hz*0.62)
    sky+=glow(0.62,hz,0.18,col(255,190,120),0.9)
    sky=clouds(sky,11,0.02,0.45,col(255,170,160),0.55,3,0.5)
    sky=clouds(sky,12,0.05,0.35,col(120,110,190),0.35,5,0.55)
    img=sky.copy()
    hc=col(240,170,140)
    for i,(seed,base,amp,c,hz_) in enumerate([(1,0.47,0.16,col(150,110,150),0.55),(2,0.53,0.17,col(90,62,92),0.3),(3,0.59,0.13,col(40,28,45),0.1)]):
        t=np.minimum(ridge(seed,base,amp,8,True,4+i*2),hz-0.004)
        layer(img,t,lerp(c,hc,hz_),light=0.8,fogc=lerp(hc,col(255,200,170),0.3))
        # sis
        fog=np.exp(-((yn-t.max()+0.02)/0.03)**2)[...,None]*0
    reflect(img,hz,0.6)
    # kıyı
    shore=0.9+0.02*fbm1(W,5,7,3)
    layer(img,shore,col(22,20,26))
    foam=np.exp(-((yn-shore[None,:])/0.004)**2)[...,None]*col(230,220,215)*0.5
    img+=foam
    finish(img,'zirve')

def gece():
    hz=0.66
    sky=grad([(0,col(6,10,28)),(0.5,col(16,28,66)),(0.66,col(44,62,112))], yn)
    stars(sky,2600,5,0.62)
    sky+=glow(0.74,0.2,0.05,col(220,230,255),0.9)+glow(0.74,0.2,0.2,col(120,140,210),0.35)
    mo=np.sqrt((X-0.74*W)**2+(Y-0.2*H)**2)<W*0.016
    sky[mo]=col(240,242,250)
    sky=clouds(sky,21,0.25,0.55,col(60,70,110),0.35,4,0.55)
    img=sky.copy()
    for i,(seed,base,amp,c) in enumerate([(4,0.52,0.16,col(48,62,104)),(5,0.58,0.15,col(26,34,64)),(6,0.64,0.1,col(10,14,30))]):
        layer(img,np.minimum(ridge(seed,base,amp,8,True,4+i*2),hz-0.004),c,light=-0.6,fogc=col(50,66,110))
    reflect(img,hz,0.5,8)
    finish(img,'gece',0.45)

def sis():
    sky=grad([(0,col(120,160,170)),(0.4,col(200,214,200)),(0.55,col(246,226,190))], yn)
    sky+=glow(0.3,0.42,0.2,col(255,230,180),0.6)
    img=sky.copy()
    fogc=col(225,228,210)
    n=7
    for i in range(n):
        t=0.36+i*0.085
        top=ridge(30+i,t,0.07+0.01*i,6,False,3+i)
        k=i/(n-1)
        c=lerp(lerp(col(120,150,140),fogc,0.65),col(18,40,36),k**0.8)
        layer(img,top,c)
        # tepelerin dibinde sis
        fog=np.clip(1-(yn-top[None,:])/0.06,0,1)*(yn>top[None,:])
        img=img*(1-fog[...,None]*0.0)
        if i<n-1:
            band=np.exp(-((yn-(top.mean()+0.07))/0.035)**2)[...,None]
            img=lerp(img,fogc,band*0.55*(1-k*0.6))
    finish(img,'sis',0.3)

def kumul():
    sky=grad([(0,col(52,86,150)),(0.35,col(140,145,175)),(0.5,col(235,180,135))], yn)
    sky+=glow(0.8,0.48,0.13,col(255,220,170),0.5)
    img=sky.copy()
    for i in range(5):
        base=0.45+i*0.12
        x=xn[0]
        top=base-0.07*np.sin(x*np.pi*(1.2+i*0.4)+i*1.7)-0.03*fbm1(W,4,40+i,3)
        k=i/4
        c=lerp(col(230,170,120),col(150,80,50),k)
        img2=img.copy(); layer(img2,top,c)
        # gölge tarafı: tepeden sonra eğim
        img=img2
    finish(img,'kumul',0.3)

def okyanus():
    hz=0.58
    sky=grad([(0,col(40,70,140)),(0.3,col(110,140,200)),(0.5,col(230,180,200)),(0.58,col(255,210,180))], yn)
    sky=clouds(sky,51,0.05,0.5,col(255,235,240),0.7,2,0.5)
    sky=clouds(sky,52,0.1,0.5,col(170,150,200),0.4,4,0.56)
    sky+=glow(0.45,hz,0.12,col(255,220,180),0.7)
    img=sky.copy()
    reflect(img,hz,0.62,55)
    sea=grad([(0,col(70,100,150)),(1,col(15,30,60))],(yn-hz)/(1-hz))
    m=yn>=hz; img[m]=lerp(img[m],sea[m],0.45)
    finish(img,'okyanus',0.35)

def aurora():
    hz=0.68
    sky=grad([(0,col(4,8,22)),(0.6,col(10,30,50)),(0.68,col(20,50,70))], yn)
    stars(sky,1800,61,0.6)
    for j,(seed,cy,c,w) in enumerate([(62,0.3,col(80,255,170),0.06),(63,0.22,col(150,90,255),0.05),(64,0.36,col(60,220,200),0.04)]):
        curve=cy+0.13*fbm1(W,4,seed,2)+0.04*np.sin(xn[0]*7+seed)
        d=(yn-curve[None,:])
        curtain=np.exp(-(np.maximum(d,0)/w)**2)*np.exp(-(np.minimum(d,0)/(w*3.5))**2)
        rays=(0.35+0.65*smooth(fbm1(W,5,seed+5,12)*0.5+0.5,15)**1.5)[None,:]*(0.5+0.5*smooth(fbm1(W,3,seed+9,3)*0.5+0.5,5))[None,:]
        sky+=(curtain*rays*0.75)[...,None]*c
    img=sky.copy()
    for i,(seed,base,amp,c) in enumerate([(65,0.56,0.15,col(150,170,190)),(66,0.62,0.13,col(40,55,70)),(67,0.68,0.08,col(10,16,24))]):
        layer(img,np.minimum(ridge(seed,base,amp,8,True,4+i*2),hz-0.004),c,light=1.0,fogc=col(30,70,80))
    reflect(img,hz,0.55,68)
    finish(img,'aurora',0.4)

for f in sys.argv[1:]: globals()[f]()
