# Writes the small test PDFs in this folder: a base file that passes, and
# files that each break one PDF/A-2a or PDF/UA-1 rule. veraPDF's results on
# them are in verapdf-1.30.4-failed.json (regenerate both together:
#   python3 gen.py && java -cp "<veraPDF bin>/*" org.verapdf.apps.GreenfieldCliWrapper --flavour 2a --format mrr .
# ). Invented content only.
import struct

def icc(cls=b'mntr', cs=b'RGB ', ver=0x02):
    h = bytearray(128); h[8] = ver; h[12:16] = cls; h[16:20] = cs; h[36:40] = b'acsp'
    h[0:4] = struct.pack('>I', 132)
    return bytes(h) + b'\x00\x00\x00\x00'

def build(name, content=b"BT /F1 12 Tf 72 700 Td (Hi) Tj ET", catalog=b"", page=b"", font=b"/Type /Font /Subtype /Type1 /BaseFont /Helvetica", extra_res=b"", extra_objs=[], xmp=None, post=b"", intents=None):
    objs = {}
    objs[1] = b"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Metadata 5 0 R " + (intents or b"/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB) /DestOutputProfile 6 0 R >>]") + b" " + catalog + b" >>"
    objs[2] = b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>"
    objs[3] = b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 7 0 R >> " + extra_res + b" >> " + page + b" >>"
    objs[4] = b"<< /Length %d >>\nstream\n" % len(content) + content + b"\nendstream"
    x = xmp if xmp is not None else b'<?xpacket begin="\xef\xbb\xbf" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/"><pdfaid:part>2</pdfaid:part><pdfaid:conformance>A</pdfaid:conformance></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>'
    objs[5] = b"<< /Type /Metadata /Subtype /XML /Length %d >>\nstream\n" % len(x) + x + b"\nendstream"
    p = icc()
    objs[6] = b"<< /N 3 /Length %d >>\nstream\n" % len(p) + p + b"\nendstream"
    objs[7] = b"<< " + font + b" >>"
    for i, o in enumerate(extra_objs):
        objs[8 + i] = o
    out = b"%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"; offs = {}
    for n in sorted(objs):
        offs[n] = len(out); out += b"%d 0 obj\n" % n + objs[n] + b"\nendobj\n"
    xr = len(out); N = max(objs) + 1
    out += b"xref\n0 %d\n0000000000 65535 f \n" % N + b"".join(b"%010d 00000 n \n" % offs[n] for n in range(1, N))
    out += b"trailer << /Size %d /Root 1 0 R /ID [<00112233445566778899aabbccddeeff> <00112233445566778899aabbccddeeff>] >>\nstartxref\n%d\n%%%%EOF\n" % (N, xr) + post
    open(name + '.pdf', 'wb').write(out)

build('base')
build('posteof', post=b"junk after eof")
build('needsrender', catalog=b"/NeedsRendering true")
build('requirements', catalog=b"/Requirements [<< /Type /Requirement /S /EnableJavaScripts >>]")
build('catalogaa', catalog=b"/AA << /WC << /S /JavaScript /JS (x) >> >>")
build('pageaa', page=b"/AA << /O << /S /JavaScript /JS (x) >> >>")
build('presteps', page=b"/PresSteps << /Type /NavNode >>")
build('fontnotype', font=b"/Subtype /Type1 /BaseFont /Helvetica")
build('ttnofirst', font=b"/Type /Font /Subtype /TrueType /BaseFont /Arial /LastChar 105 /Widths [500 500]")
build('ttbadwidths', font=b"/Type /Font /Subtype /TrueType /BaseFont /Arial /FirstChar 72 /LastChar 105 /Widths [500 500]")
build('t1nostd', font=b"/Type /Font /Subtype /Type1 /BaseFont /Futura")
build('ff3sub', font=b"/Type /Font /Subtype /Type1 /BaseFont /ABCDEF+Foo /FirstChar 72 /LastChar 72 /Widths [500] /FontDescriptor 8 0 R", extra_objs=[b"<< /Type /FontDescriptor /FontName /ABCDEF+Foo /Flags 32 /FontBBox [0 0 1 1] /ItalicAngle 0 /Ascent 1 /Descent 0 /CapHeight 1 /StemV 1 /FontFile3 9 0 R >>", b"<< /Subtype /Bogus /Length 4 >>\nstream\nabcd\nendstream"])
p = icc(b'scnr')
build('iccclass', extra_objs=[b"<< /N 3 /Length %d >>\nstream\n" % len(p) + p + b"\nendstream"], intents=b"/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (x) /DestOutputProfile 8 0 R >>]")
p2 = icc()
build('twointents', extra_objs=[b"<< /N 3 /Length %d >>\nstream\n" % len(p2) + p2 + b"\nendstream"], intents=b"/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (x) /DestOutputProfile 6 0 R >> << /Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (y) /DestOutputProfile 8 0 R >>]")
build('pdfxref', intents=b"/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB) /DestOutputProfile 6 0 R >> << /Type /OutputIntent /S /GTS_PDFX /OutputConditionIdentifier (y) /DestOutputProfileRef << /URL (x) >> >>]")
base_x = b'<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/"><pdfaid:part>2</pdfaid:part><pdfaid:conformance>A</pdfaid:conformance></rdf:Description></rdf:RDF></x:xmpmeta>'
build('xmpbytes', xmp=b'<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d" bytes="100"?>' + base_x + b'<?xpacket end="w"?>')
build('xmpenc', xmp=b'<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d" encoding="UTF-8"?>' + base_x + b'<?xpacket end="w"?>')
build('xmpbroken', xmp=b'<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>' + base_x[:-20] + b'<?xpacket end="w"?>')
build('xmputf16', xmp=('<?xpacket begin="\ufeff" id="W5M0MpCehiHzreSzNTczkc9d"?>' + base_x.decode() + '<?xpacket end="w"?>').encode('utf-16-be'))
build('deepq', content=b"q " * 30 + b"BT /F1 12 Tf 72 700 Td (Hi) Tj ET" + b" Q" * 30)
gsres = lambda d: b"/ExtGState << /G1 << /Type /ExtGState " + d + b" >> >>"
gsdraw = b"/G1 gs BT /F1 12 Tf 72 700 Td (Hi) Tj ET"
build('gstr', content=gsdraw, extra_res=gsres(b"/TR /Identity"))
build('gstr2', content=gsdraw, extra_res=gsres(b"/TR2 /Identity"))
build('gstr2def', content=gsdraw, extra_res=gsres(b"/TR2 /Default"))
build('gshtp', content=gsdraw, extra_res=gsres(b"/HTP [1 2]"))
build('gsbm', content=gsdraw, extra_res=gsres(b"/BM /Bogus"))
build('gsunused', extra_res=gsres(b"/TR /Identity /BM /Bogus"))
build('riop', content=b"/Bogus ri BT /F1 12 Tf 72 700 Td (Hi) Tj ET")
img = lambda d: b"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 " + d + b" /Length 1 >>\nstream\n\x80\nendstream"
xres = b"/XObject << /Im1 8 0 R >>"
draw = b"q 10 0 0 10 100 100 cm /Im1 Do Q BT /F1 12 Tf 72 700 Td (Hi) Tj ET"
build('iminterp', content=draw, extra_res=xres, extra_objs=[img(b"/Interpolate true")])
build('imopi', content=draw, extra_res=xres, extra_objs=[img(b"/OPI << /2.0 << /Type /OPI >> >>")])
build('imalt', content=draw, extra_res=xres, extra_objs=[img(b"/Alternates []")])
build('imintent', content=draw, extra_res=xres, extra_objs=[img(b"/Intent /Bogus")])
build('immask', content=draw, extra_res=xres, extra_objs=[img(b"/Mask 9 0 R"), b"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1 >>\nstream\n\x80\nendstream"])
build('imunused', extra_res=xres, extra_objs=[img(b"/Interpolate true")])
build('inlineinterp', content=b"q 10 0 0 10 100 100 cm BI /W 1 /H 1 /CS /G /BPC 8 /I true ID \x80 EI Q BT /F1 12 Tf 72 700 Td (Hi) Tj ET")
build('psxobj', content=b"/P1 Do BT /F1 12 Tf 72 700 Td (Hi) Tj ET", extra_res=b"/XObject << /P1 8 0 R >>", extra_objs=[b"<< /Type /XObject /Subtype /PS /Length 2 >>\nstream\n%x\nendstream"])
build('noheaderbin')
d = open('noheaderbin.pdf', 'rb').read().replace(b"%\xe2\xe3\xcf\xd3\n", b"%abcd\n", 1)
open('noheaderbin.pdf', 'wb').write(d)
