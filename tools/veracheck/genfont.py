"""Small invented tagged PDFs that each use one font, embedded in the many ways PDF allows, some with
mistakes. genfont.py FOLDER SEED COUNT. Needs pikepdf, fontTools and the Debian/Ubuntu packages
fonts-liberation, fonts-dejavu, fonts-noto-cjk, fonts-texgyre and fonts-lmodern (paths below)."""
import sys,os,random,io,glob
from gen import *
from fontTools.ttLib import TTFont
from fontTools import subset
TT=["/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf","/usr/share/fonts/truetype/liberation/LiberationSerif-Bold.ttf","/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"]
OT=["/usr/share/texmf/fonts/opentype/public/tex-gyre/texgyretermes-regular.otf","/usr/share/texmf/fonts/opentype/public/tex-gyre/texgyrecursor-regular.otf"]
from fontTools.ttLib import TTCollection
import tempfile
CJK=os.path.join(tempfile.gettempdir(),"veracheck-cjk.otf")
if not os.path.exists(CJK):
    c=TTCollection("/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc")[0]; o=subset.Options(); o.layout_features=[]; o.glyph_names=True; o.notdef_outline=True; s_=subset.Subsetter(o); s_.populate(text="".join(map(chr,range(32,383)))); s_.subset(c); c.save(CJK)
from fontTools.t1Lib import T1Font as _T
_t=_T("/usr/share/texmf/fonts/type1/public/lm/lmr10.pfb"); _g=_t.getGlyphSet(); LM={}
from fontTools.pens.basePen import NullPen
for _n in "T o t a l space d u e one comma two three four period five six A m n c f eacute r".split():
    _x=_g[_n]; _x.draw(NullPen()); LM[_n]=_x.width
ROS=CJK
import functools
@functools.lru_cache(None)
def FULL(p): return TTFont(p).getBestCmap()
T="Total due 1,234.56 Amount café"
def sub(path,text,R,drop=()):
    o=subset.Options(); o.notdef_outline=True; o.glyph_names=True; o.name_IDs=["*"]; o.legacy_cmap=True; o.symbol_cmap=True; o.drop_tables+=["FFTM","GSUB","GPOS","GDEF"]; o.layout_features=[]; o.desubroutinize=R.random()<.5; o.hinting=False
    f=TTFont(path); s=subset.Subsetter(o); s.populate(text=text); s.subset(f); b=io.BytesIO(); f.save(b); b.seek(0); return TTFont(b),b.getvalue()
def stream(d,b,**k):
    s=d.p.make_stream(b); 
    for a,v in k.items(): s[N("/"+a)]=v
    return s
def tu(d,m,n):
    L=[f"<{c:0{2*n}X}> <{ord(u):04X}>" for c,u in m.items()]
    return d.p.make_stream(("/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CMapName /X def /CMapType 2 def 1 begincodespacerange <"+"00"*n+"> <"+"FF"*n+f"> endcodespacerange {len(L)} beginbfchar\n"+"\n".join(L)+"\nendbfchar endcmap end end").encode())
from fontTools.t1Lib import T1Font
from fontTools.misc import eexec
PFB="/usr/share/texmf/fonts/type1/public/lm/lmr10.pfb"
def t1sub(R,keep,enc,names):
    import re
    raw=open(PFB,"rb").read(); seg=[]; i=0
    while raw[i]==0x80 and raw[i+1]!=3:
        n=int.from_bytes(raw[i+2:i+6],"little"); seg.append(raw[i+6:i+6+n]); i+=6+n
    clear,enc_,tail=seg[0],seg[1],seg[2]
    p,_=eexec.decrypt(enc_,55665); k=p.index(b"/CharStrings"); head=p[:k]; m=re.match(rb"/CharStrings (\d+)([^\n]*?begin\s*)",p[k:]); j=k+m.end(); items=[]; end=b""
    while True:
        q=re.match(rb"\s*/(\S+) (\d+) (RD|-\|) ",p[j:])
        if not q: end=p[j:]; break
        n=int(q.group(2)); a=j+q.end(); z=re.match(rb"\s*(ND|\|-)[ \r\n]*",p[a+n:]); items.append((q.group(1),p[j:a+n+z.end()])); j=a+n+z.end()
    w={g.encode() for g in keep}|{b".notdef"}; it=[b for g,b in items if g in w]
    body=head+(b"/CharStrings %d dict dup begin\n"%len(it))+b"".join(it)+end
    c,_=eexec.encrypt(body,55665)
    a=clear.index(b"/Encoding"); z=clear.index(b"def",clear.index(b"readonly",a))+3 if b"readonly def" in clear[a:] else a
    if enc: e=b"/Encoding 256 array\n0 1 255 {1 index exch /.notdef put} for\n"+b"".join(b"dup %d /%s put\n"%(v,names[c_].encode()) for c_,v in enc.items())+b"readonly def"
    else: e=b"/Encoding StandardEncoding def"
    clear=clear[:a]+e+clear[z:]
    return clear,c,tail
def font(R):
    d=Doc(); text="".join(R.sample(sorted(set(T)),R.randint(3,10))); have=text if R.random()<.75 else text[:-1]
    kind=R.choice(["tt","tt","t1c","t1","cidtt","cidcff","cidcff","cidros","cidros"]); path=R.choice(TT if "tt" in kind else [ROS] if kind=="cidros" else OT)
    f,raw=sub(path,have,R)
    if kind=="tt":
        v=R.choice(["all","all","10","31","30","30only","many","1031","1031"])
        def tab(p,e,m):
            from fontTools.ttLib.tables._c_m_a_p import CmapSubtable
            t=CmapSubtable.newSubtable(4 if p==3 else 6); t.platformID,t.platEncID,t.language,t.cmap=p,e,0,m; return t
        b0=f.getBestCmap(); mac={chr(k).encode("mac_roman","ignore")[0]:g for k,g in b0.items() if chr(k).encode("mac_roman","ignore")}
        hi={0xF000+(65+i if R.random()<.5 else ord(c)):b0[ord(c)] for i,c in enumerate(text) if ord(c) in b0}
        if v!="all":
            f["cmap"].tables={"1031":[tab(1,0,mac),tab(3,1,dict(b0))],"10":[tab(1,0,mac)],"31":[tab(3,1,dict(b0))],"30":[tab(1,0,mac),tab(3,0,hi)],"30only":[tab(3,0,hi)],"many":[tab(1,0,mac),tab(3,0,hi),tab(3,1,dict(b0))]}[v]
        if R.random()<.1: del f["post"]; 
        b=io.BytesIO(); f.save(b); raw=b.getvalue()
        keep=b0
    order=f.getGlyphOrder(); up=f["head"].unitsPerEm; hm=f["hmtx"]
    fcm=FULL(path); names={c:fcm[ord(c)] for c in text}
    w=(lambda g:LM.get(g,500)) if kind=="t1" else (lambda g:(hm[g][0]*1000/up) if g in order else 500)
    tag=R.choice(["ABCDEF+","ABCDEF+","ABCDEF+",""]); bf=N("/"+tag+"Test"); flags=R.choice([32,32,32,4])
    fd=D(Type=N.FontDescriptor,FontName=bf,Flags=flags,Ascent=800,Descent=-200,CapHeight=700,ItalicAngle=0,StemV=80,FontBBox=A([0,-200,1000,900]))
    bad=R.random()<.15
    if kind in("tt","t1c","t1"):
        cs={c:c.encode("cp1252")[0] for c in text}; enc=R.choice(["Win","Win","Win","Mac","none","Diff","DiffOnly"])
        if enc=="Mac": cs={c:c.encode("mac_roman")[0] for c in text}
        if enc in("Diff","DiffOnly") : cs={c:65+i for i,c in enumerate(text)}
        x=D(Type=N.Font,Subtype=N.TrueType if kind=="tt" else N.Type1,BaseFont=bf,FontDescriptor=None or d.p.make_indirect(fd)); lo,hi=min(cs.values()),max(cs.values())
        W=[0]*(hi-lo+1)
        for c,k in cs.items(): W[k-lo]=round(w(names[c])+(50 if bad else 0),R.choice([0,3]))
        x.FirstChar=lo; x.LastChar=hi; x.Widths=A(W)
        dn=[N("/"+(names[c] if R.random()<.9 else R.choice(["weird","g12","uni0041","A.alt"]))) for c in text]
        if enc=="Win": x.Encoding=N.WinAnsiEncoding
        elif enc=="Mac": x.Encoding=N.MacRomanEncoding
        elif enc=="Diff": x.Encoding=D(Type=N.Encoding,BaseEncoding=N.WinAnsiEncoding,Differences=A([65]+dn))
        elif enc=="DiffOnly": x.Encoding=D(Type=N.Encoding,Differences=A([65]+dn))
        if kind=="t1":
            seg=t1sub(R,[names[c] for c in have],cs if enc=="none" and R.random()<.5 else None,names)
            fd.FontFile=stream(d,seg[0]+seg[1]+seg[2],Length1=len(seg[0]),Length2=len(seg[1]),Length3=len(seg[2]))
            if R.random()<.5:
                l=[names[c] for c in have]
                if R.random()<.4: l=l[:-1] if R.random()<.5 else l+["zed"]
                if R.random()<.2: l=[".notdef"]+l
                fd.CharSet=pikepdf.String("".join("/"+g for g in l))
        elif kind=="tt": fd.FontFile2=stream(d,raw,Length1=len(raw))
        else:
            if R.random()<.7: fd.FontFile3=stream(d,f.getTableData("CFF ") if hasattr(f,"getTableData") else raw,Subtype=N.Type1C)
            else: fd.FontFile3=stream(d,raw,Subtype=N.OpenType)
            if R.random()<.5:
                l=[g for g in order if g!=".notdef"]
                if R.random()<.4: l=l[:-1] if R.random()<.5 else l+["zed"]
                if R.random()<.2: l=[".notdef"]+l
                fd.CharSet=pikepdf.String("".join("/"+g for g in l))
        if R.random()<.6: x.ToUnicode=tu(d,{k:c for c,k in cs.items()},1)
        show="".join(f"{k:02X}" for k in cs.values())
    else:
        gid={c:order.index(names[c]) if names[c] in order else len(order)+3 for c in text}; cid=dict(gid)
        if kind=="cidros": cid={c:int(names[c][3:]) for c in text}
        q=D(Type=N.Font,Subtype=N.CIDFontType2 if kind=="cidtt" else N.CIDFontType0,BaseFont=bf,CIDSystemInfo=D(Registry=pikepdf.String("Adobe"),Ordering=pikepdf.String(R.choice(["Identity"]*3+["Japan1","GB1","Korea1"])),Supplement=0),FontDescriptor=d.p.make_indirect(fd))
        if kind=="cidtt":
            fd.FontFile2=stream(d,raw,Length1=len(raw)); r=R.random()
            if r<.5: q.CIDToGIDMap=N.Identity
            elif r<.9:
                cid={c:100+i for i,c in enumerate(text)}; m=bytearray(2*(100+len(text)))
                for c in text: m[2*cid[c]:2*cid[c]+2]=gid[c].to_bytes(2,"big")
                q.CIDToGIDMap=d.p.make_stream(bytes(m))
        else: fd.FontFile3=stream(d,f.getTableData("CFF "),Subtype=N.CIDFontType0C)
        if R.random()<.5:
            n=len(order); cs_=set(range(n)) if kind!="cidros" else {int(g[3:]) if g!=".notdef" else 0 for g in order}; s=bytearray((max(list(cid.values())+[n])+8)//8+1)
            u=cs_ if not(kind=="cidtt" and "/CIDToGIDMap" in q and isinstance(q.CIDToGIDMap,Stream)) else set(cid.values())|{0}
            if R.random()<.4 and len(u)>2: u.discard(R.choice(sorted(u)))
            if R.random()<.2: u.add(max(u)-1 if kind=="cidros" else n+1)
            for z in u: s[z//8]|=128>>(z%8)
            fd.CIDSet=d.p.make_stream(bytes(s))
        q.DW=1000; q.W=A([z for c in text for z in (cid[c],A([round(w(names[c])+(50 if bad else 0),2)]))])
        code=dict(cid); e=N("/Identity-H"); r=R.random()
        if r<.3:
            code={c:0x2000+i for i,c in enumerate(text)}; body="\n".join(f"<{code[c]:04X}> <{code[c]:04X}> {cid[c]}" for c in text)
            e=stream(d,f"/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CIDSystemInfo 3 dict dup begin /Registry (Adobe) def /Ordering (Identity) def /Supplement 0 def end def /CMapName /My def /CMapType 1 def /WMode 0 def 1 begincodespacerange <0000> <FFFF> endcodespacerange {len(text)} begincidrange\n{body}\nendcidrange endcmap end end".encode(),Type=N.CMap,CMapName=N.My,CIDSystemInfo=D(Registry=pikepdf.String("Adobe"),Ordering=pikepdf.String("Identity"),Supplement=0),WMode=0)
        elif r<.6: e=N("/"+R.choice(["UniJIS-UTF16-H","90ms-RKSJ-H","Adobe-Japan1-2","UniGB-UCS2-H","Nonsense","UniKS-UTF8-H","GBK2K-V","H","UniCNS-UTF16-H","EUC-H","UniKS-UCS2-V","B5pc-H","KSCms-UHC-H","Adobe-GB1-3"]))
        x=D(Type=N.Font,Subtype=N.Type0,BaseFont=bf,Encoding=e,DescendantFonts=A([d.p.make_indirect(q)]))
        if R.random()<.6: x.ToUnicode=tu(d,{k:c for c,k in code.items()},2)
        show="".join(f"{k:04X}" for k in code.values())
        if R.random()<.1: show+="0000"
        if 0 and R.random()<.3: show+="".join("%02X"%R.choice([0,0x20,0x41,0x81,0x8E,0xA1,0xB0,0xC4,0xE1,0xFE,0x30,0xD8,0x40,R.randrange(256)]) for _ in range(R.randint(1,9)))
    d.pd.Resources=D(Font=D(F1=d.p.make_indirect(x))); e=d.add(d.doc,"P"); d.mark(e,f"BT /F1 12 Tf 50 700 Td {'3 Tr ' if R.random()<.1 else ''}<{show}> Tj ET")
    d.p.Root.LPKind=pikepdf.String(kind)
    return d
if __name__=="__main__":
    out,seed,n=sys.argv[1],int(sys.argv[2]),int(sys.argv[3]); os.makedirs(out,exist_ok=True)
    for i in range(n):
        try: font(random.Random(f"font{seed+i}")).save(f"{out}/font-{seed+i:04d}.pdf")
        except Exception as e: print(seed+i,type(e).__name__,e)
