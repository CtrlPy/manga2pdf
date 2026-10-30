"""Compare S2 vs S3 on the validation fixture across the agreed criteria."""
import hashlib, os, sys, subprocess, pikepdf, impl

SRC='val/Vol01'
def sha(b): return hashlib.sha256(b).hexdigest()[:16]

def describe(pdf_path):
    """Per-page: MediaBox, orientation, image filter, hash of the EMBEDDED image stream."""
    rows=[]
    with pikepdf.Pdf.open(pdf_path) as pdf:
        for page in pdf.pages:
            mb=[float(x) for x in page.MediaBox]
            w,h=round(mb[2]-mb[0],2), round(mb[3]-mb[1],2)
            xo=page.get('/Resources',{}).get('/XObject',{})
            img=list(xo.values())[0]
            filt=str(img.get('/Filter'))
            raw=img.read_raw_bytes()
            rows.append(dict(w=w,h=h,orient='landscape' if w>h else 'portrait',
                             filt=filt, px=(int(img.Width),int(img.Height)), hash=sha(raw), nbytes=len(raw)))
    return rows

for name, fn in (('S2', impl.s2), ('S3', impl.s3)):
    fn(SRC, f'v_{name}.pdf')

a, b = describe('v_S2.pdf'), describe('v_S3.pdf')
print(f"1. PAGE COUNT        S2={len(a)}  S3={len(b)}  -> {'MATCH' if len(a)==len(b) else 'DIFFER'}")
order_same = [r['hash'] for r in a] == [r['hash'] for r in b]
print(f"2. PAGE ORDER        image-stream hash sequence identical: {order_same}")
geom_same = all((x['w'],x['h'],x['orient'],x['px'])==(y['w'],y['h'],y['orient'],y['px']) for x,y in zip(a,b))
print(f"3. GEOMETRY          MediaBox + pixel dims + orientation identical: {geom_same}")
filt_same = all(x['filt']==y['filt'] for x,y in zip(a,b))
print(f"4. PDF FILTERS       identical on every page: {filt_same}")

# 5. no unwanted re-encoding: embedded JPEG stream must equal the source file byte-for-byte
print("5. SOURCE PRESERVATION (embedded stream vs source file bytes)")
srcs=sorted(os.listdir(SRC))
for label, rows in (('S2',a), ('S3',b)):
    exact=reenc=0
    for f, r in zip(srcs, rows):
        raw=open(os.path.join(SRC,f),'rb').read()
        if sha(raw)==r['hash']: exact+=1
        else: reenc+=1
    print(f"     {label}: {exact}/{len(rows)} byte-identical to source, {reenc} re-encoded")
print("     (PNG/WebP are necessarily recompressed by img2pdf; JPEG must pass through untouched)")
print("     per-format detail:")
for f, r2, r3 in zip(srcs, a, b):
    raw=open(os.path.join(SRC,f),'rb').read()
    if f.endswith(('.png','.webp')) or f.startswith(('028','029','030')):
        print(f"       {f:12} {r2['px'][0]}x{r2['px'][1]:<5} {r2['filt']:<14} "
              f"S2{'=src' if sha(raw)==r2['hash'] else '≠src'} S3{'=src' if sha(raw)==r3['hash'] else '≠src'} "
              f"{'S2==S3' if r2['hash']==r3['hash'] else 'S2!=S3'}")
print(f"6. FILE SIZE         S2={os.path.getsize('v_S2.pdf'):,}  S3={os.path.getsize('v_S3.pdf'):,}  "
      f"delta={os.path.getsize('v_S3.pdf')-os.path.getsize('v_S2.pdf'):+,} bytes")
