"""The two candidate conversion strategies, written as the core would implement them."""
import io, os, glob, img2pdf, pikepdf

def pages(src): return sorted(glob.glob(f'{src}/*'))

def s2(src, out, on_page=None, cancel=None):
    """Streaming: one img2pdf call for the whole volume. No mid-volume seam."""
    tmp = out + '.partial'
    try:
        with open(tmp, 'wb') as f:
            img2pdf.convert(pages(src), outputstream=f)
        os.replace(tmp, out)
    except BaseException:
        if os.path.exists(tmp): os.unlink(tmp)
        raise

def s3(src, out, on_page=None, cancel=None):
    """Per-page convert + pikepdf merge. Seam between pages = progress + cancellation."""
    tmp = out + '.partial'
    files = pages(src)
    doc = pikepdf.Pdf.new()
    try:
        for i, p in enumerate(files):
            if cancel is not None and cancel():
                raise KeyboardInterrupt(f'cancelled before page {i+1}')
            one = pikepdf.Pdf.open(io.BytesIO(img2pdf.convert([p])))
            doc.pages.extend(one.pages)
            if on_page: on_page(i + 1, len(files))
        doc.save(tmp)
        os.replace(tmp, out)
    except BaseException:
        if os.path.exists(tmp): os.unlink(tmp)
        raise
    finally:
        doc.close()
