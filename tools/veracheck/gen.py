"""Small invented tagged PDFs for comparing two checkers. gen.py FOLDER SEED COUNT KIND"""
import sys,os,random,json
import pikepdf
from pikepdf import Name as N, Dictionary as D, Array as A, Stream
XMP=b'''<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"><pdfuaid:part>1</pdfuaid:part><dc:title><rdf:Alt><rdf:li xml:lang="x-default">T</rdf:li></rdf:Alt></dc:title></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>'''
class Doc:
    def __init__(s):
        s.p=pikepdf.new(); s.pg=s.p.add_blank_page(page_size=(612,792)); s.pd=s.pg.obj; r=s.p.Root
        r.Lang=pikepdf.String("en"); r.MarkInfo=D(Marked=True); r.ViewerPreferences=D(DisplayDocTitle=True)
        m=Stream(s.p,XMP); m.Type=N.Metadata; m.Subtype=N.XML; r.Metadata=s.p.make_indirect(m)
        s.root=s.p.make_indirect(D(Type=N.StructTreeRoot,K=A([]))); r.StructTreeRoot=s.root
        s.doc=s.el("Document",s.root); s.root.K=A([s.doc]); s.pt=[]; s.pd.StructParents=0; s.pd.Tabs=N.S; s.mc=A([]); s.nums={}; s.content=[]
    def el(s,t,parent,**k):
        e=s.p.make_indirect(D(Type=N.StructElem,S=N("/"+t),P=parent,**k)); return e
    def add(s,parent,t,**k):
        e=s.el(t,parent,**k)
        if "/K" not in parent: parent.K=A([])
        parent.K.append(e); return e
    def mark(s,e,ops="0 0 m 10 10 l S"):
        i=len(s.mc); s.mc.append(e); s.content.append(f"/P <</MCID {i}>> BDC {ops} EMC")
        if "/K" not in e: e.K=A([])
        e.K.append(D(Type=N.MCR,Pg=s.pd,MCID=i))
    def save(s,f):
        s.pd.Contents=s.p.make_stream("\n".join(s.content).encode())
        n=A([0,s.p.make_indirect(s.mc)])
        for k in sorted(s.nums): n.append(k); n.append(s.nums[k])
        s.root.ParentTree=s.p.make_indirect(D(Nums=n)); s.root.ParentTreeNextKey=100
        s.p.save(f)
def table(R):
    d=Doc(); t=d.add(d.doc,"Table"); rows=R.randint(1,4); cols=R.randint(1,4); ids=[]; tds=[]
    groups=R.random()<.3; hdrs=R.random()
    parent=t
    simple=R.random()<.35
    for r in range(rows):
        if groups: parent=d.add(t,"THead" if r==0 else R.choice(["TBody","TBody","TFoot"]))
        tr=d.add(parent,"TR")
        n=cols if simple or R.random()<.7 else max(0,cols+R.choice([-1,1]))
        for c in range(n):
            th= (r==0 and hdrs<.8) or (c==0 and hdrs>.5 and R.random()<.8) or R.random()<.05
            e=d.add(tr,"TH" if th else "TD"); a=D(O=N.Table)
            if not simple or R.random()<.1:
                if R.random()<.15: a.ColSpan=R.choice([1,2,2,3])
                if R.random()<.15: a.RowSpan=R.choice([1,2,2,3])
            if th and R.random()<.6: a.Scope=N("/"+R.choice(["Row","Column","Column","Both"]))
            if th and R.random()<.5: i=f"h{len(ids)}"; e.ID=pikepdf.String(i); ids.append(i)
            if len(a.keys())>1: e.A=a if R.random()<.8 else A([a])
            if not th: tds.append((e,a))
    if R.random()<.5:
        for e,a in tds:
            if R.random()<.6:
                a.Headers=A([pikepdf.String(R.choice(ids+["zz"]) if ids and R.random()<.9 else "zz") for _ in range(R.randint(1,2))]) if R.random()<.95 else A([]); e.A=a
    return d
def form(R):
    d=Doc(); af=A([]); d.p.Root.AcroForm=D(Fields=af); annots=A([]); d.pd.Annots=annots; k=1
    for i in range(R.randint(1,3)):
        f=d.add(d.doc,"Form") if R.random()<.85 else d.add(d.doc,"Div")
        if R.random()<.15: f.A=D(O=N.PrintField,Role=N("/"+R.choice(["rb","cb","tv"])))
        if R.random()<.3: d.add(f,"Span")
        if R.random()<.3: d.mark(f)
        par=None
        if R.random()<.4:
            par=d.p.make_indirect(D(FT=N.Tx,Kids=A([])))
            if R.random()<.8: par.T=pikepdf.String(f"p{i}")
            if R.random()<.5: par.TU=pikepdf.String("tip")
            af.append(par)
        for j in range(R.choice([0,1,1,1,2])):
            sub=R.choice(["Widget"]*5+["Link"])
            w=D(Type=N.Annot,Subtype=N("/"+sub),Rect=A([10,10,50,20]),F=R.choice([4,4,4,4,2]),StructParent=k)
            if sub=="Link": w.Contents=pikepdf.String("x")
            else:
                if par is None or R.random()<.3: w.T=pikepdf.String(f"t{i}{j}"); 
                if par is None: w.FT=N.Tx
                if R.random()<.5: w.TU=pikepdf.String(R.choice(["tip","tip",""]))
            w=d.p.make_indirect(w); annots.append(w)
            if sub=="Widget":
                if par is not None: w.Parent=par; par.Kids.append(w)
                elif R.random()<.9: af.append(w)
            d.nums[k]=f; k+=1
            if "/K" not in f: f.K=A([])
            f.K.append(D(Type=N.OBJR,Obj=w,Pg=d.pd))
        if "/K" in f and len(f.K)==1 and R.random()<.5: f.K=f.K[0]
        if R.random()<.2: f.Alt=pikepdf.String("alt")
    if R.random()<.5: d.p.Root.Lang and None
    if R.random()<.4:
        del d.p.Root["/Lang"]
        for e in d.doc.K:
            if R.random()<.5: e.Lang=pikepdf.String("en")
    return d
def xform(R):
    d=Doc(); xs=[]; d.pd.Resources=D(XObject=D())
    for i in range(R.randint(1,2)):
        own=R.random()<.4
        body="/Figure <</MCID 0>> BDC 0 0 m 9 9 l S EMC" if own else "0 0 m 9 9 l S"
        x=d.p.make_stream(body.encode()); x.Type=N.XObject; x.Subtype=N.Form; x.BBox=A([0,0,99,99])
        if own:
            x.StructParents=50+i; f=d.add(d.doc,"Figure",Alt=pikepdf.String("a")); d.nums[50+i]=A([f]); f.K=A([D(Type=N.MCR,Pg=d.pd,Stm=x,MCID=0)])
        elif R.random()<.2: x.StructParent=60+i; f=d.add(d.doc,"Figure",Alt=pikepdf.String("a")); d.nums[60+i]=f; f.K=A([D(Type=N.OBJR,Obj=x,Pg=d.pd)])
        d.pd.Resources.XObject[f"/X{i}"]=x; xs.append((f"/X{i}",own))
    for _ in range(R.randint(1,3)):
        n,own=R.choice(xs)
        if own: d.content.append(n+" Do")
        else:
            m=R.random()
            if m<.6: d.mark(d.add(d.doc,"Figure",Alt=pikepdf.String("b")) if R.random()<.7 or "/K" not in d.doc else d.doc.K[0],n+" Do")
            elif m<.85: d.content.append("/Artifact BMC "+n+" Do EMC")
            else: d.content.append(n+" Do")
    return d
def note(R):
    d=Doc()
    for i in range(R.randint(1,4)):
        e=d.add(R.choice([d.doc,d.doc]),"Note"); 
        if R.random()<.85: e.ID=pikepdf.String(R.choice(["a","b","c","d",""]))
        if R.random()<.2: d.add(d.doc,"P").ID=pikepdf.String("a")
    return d
def media(R):
    d=Doc(); annots=A([]); d.pd.Annots=annots
    for i in range(R.randint(1,2)):
        e=d.add(d.doc,"Annot"); clip=D(Type=N.MediaClip,S=N("/"+R.choice(["MCD","MCD","MCD","MCS"])),N=pikepdf.String("c"),D=D(Type=N.Filespec,F=pikepdf.String("v.mp4"),UF=pikepdf.String("v.mp4")))
        if R.random()<.5: clip.CT=pikepdf.String("video/mp4")
        r=R.random()
        def s(): return pikepdf.String(R.choice(["en","","text","fr"]))
        if r<.2: pass
        elif r<.5: clip.Alt=A([pikepdf.String("en"),pikepdf.String("text")])
        else: clip.Alt=A([s() for _ in range(R.randint(0,4))])
        act=D(S=N.Rendition,OP=0,R=D(Type=N.Rendition,S=N.MR,N=pikepdf.String("r"),C=clip))
        w=d.p.make_indirect(D(Type=N.Annot,Subtype=N.Screen,Rect=A([10,10,50,50]),Contents=pikepdf.String("x"),StructParent=i+1,P=d.pd,F=4))
        where=R.random()
        if where<.6: w.A=act
        elif where<.8: w.AA=D(PO=act)
        else: d.p.Root.OpenAction=act
        w=w; annots.append(w); d.nums[i+1]=e; e.K=A([D(Type=N.OBJR,Obj=w,Pg=d.pd)])
    return d
if __name__=="__main__":
    out,seed,n,kind=sys.argv[1],int(sys.argv[2]),int(sys.argv[3]),sys.argv[4]; os.makedirs(out,exist_ok=True)
    for i in range(n): globals()[kind](random.Random(f"{kind}{seed+i}")).save(f"{out}/{kind}-{seed+i:04d}.pdf")
