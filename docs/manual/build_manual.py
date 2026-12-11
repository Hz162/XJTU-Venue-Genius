"""Build the Chinese user manual from manual.json.

Requires reportlab and pypdf. Optional --render uses pypdfium2 and Pillow.
Fonts are embedded; pass --font and --bold-font on non-Windows hosts.
"""
from __future__ import annotations

import argparse
import json
from pathlib import Path
from xml.sax.saxutils import escape

from reportlab.lib import colors
from reportlab.lib.enums import TA_CENTER, TA_LEFT
from reportlab.lib.pagesizes import A4
from reportlab.lib.styles import ParagraphStyle
from reportlab.pdfbase import pdfmetrics
from reportlab.pdfbase.ttfonts import TTFont
from reportlab.platypus import (
    BaseDocTemplate, Frame, KeepTogether, PageBreak, PageTemplate,
    Paragraph, Spacer, Table, TableStyle, Image,
)

ROOT = Path(__file__).resolve().parents[2]
SOURCE = Path(__file__).with_name("manual.json")
PAGE_W, PAGE_H = A4
MARGIN = 42
CONTENT_W = PAGE_W - 2 * MARGIN
INK = colors.HexColor("#19283D")
MUTED = colors.HexColor("#53647B")
BLUE = colors.HexColor("#2256B7")
TEAL = colors.HexColor("#087F82")
PALE = colors.HexColor("#F3F6FB")
LINE = colors.HexColor("#D9E2F0")


def font_path(value: str | None, bold: bool = False) -> Path:
    if value:
        candidate = Path(value)
        if candidate.exists():
            return candidate
        raise FileNotFoundError(candidate)
    for candidate in [
        Path("C:/Windows/Fonts/msyhbd.ttc" if bold else "C:/Windows/Fonts/msyh.ttc"),
        Path("/usr/share/fonts/truetype/wqy/wqy-microhei.ttc"),
        Path("/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc"),
    ]:
        if candidate.exists():
            return candidate
    raise RuntimeError("Supply an embeddable Chinese TrueType font using --font/--bold-font")


def styles() -> dict[str, ParagraphStyle]:
    base = dict(fontName="Manual", textColor=INK, wordWrap="CJK", allowWidows=0, allowOrphans=0)
    def style(name, **options):
        return ParagraphStyle(name, **(base | options))
    return {
        "title": style("title", fontSize=23, leading=32, spaceAfter=9),
        "subtitle": style("subtitle", fontSize=10, leading=16, textColor=MUTED, spaceAfter=18),
        "heading": style("heading", fontName="ManualBold", fontSize=13, leading=19, spaceBefore=10, spaceAfter=7, keepWithNext=True),
        "body": style("body", fontSize=10, leading=17, spaceAfter=9),
        "small": style("small", fontSize=8.5, leading=13, textColor=MUTED, spaceBefore=7),
        "table": style("table", fontSize=9, leading=14),
        "tableHeader": style("tableHeader", fontName="ManualBold", fontSize=9, leading=14, textColor=colors.white),
        "boxTitle": style("boxTitle", fontName="ManualBold", fontSize=11, leading=17, spaceAfter=5),
        "boxBody": style("boxBody", fontSize=9.5, leading=16),
        "heroTitle": style("heroTitle", fontName="ManualBold", fontSize=18, leading=26, textColor=colors.white, spaceAfter=7),
        "heroBody": style("heroBody", fontSize=11, leading=19, textColor=colors.white),
        "chip": style("chip", fontSize=11, leading=18, alignment=TA_CENTER, textColor=BLUE),
        "step": style("step", fontSize=10, leading=17),
        "stepNumber": style("stepNumber", fontName="ManualBold", fontSize=12, leading=18, textColor=TEAL, alignment=TA_CENTER),
        "flow": style("flow", fontSize=9, leading=15, alignment=TA_CENTER),
    }


class ManualDoc(BaseDocTemplate):
    def __init__(self, target: Path, data: dict):
        super().__init__(str(target), pagesize=A4, leftMargin=MARGIN, rightMargin=MARGIN,
                         topMargin=64, bottomMargin=43, title=data["title"],
                         author="XJTU Venue Genius", subject=data["edition"])
        self.data = data
        frame = Frame(MARGIN, 43, CONTENT_W, PAGE_H - 107, id="manual", leftPadding=0,
                      rightPadding=0, topPadding=0, bottomPadding=0)
        self.addPageTemplates(PageTemplate(id="manual", frames=frame, onPage=self.decoration))

    def decoration(self, canvas, doc):
        canvas.saveState()
        canvas.setFillColor(BLUE)
        canvas.rect(0, PAGE_H - 7, PAGE_W, 7, fill=1, stroke=0)
        canvas.setFont("ManualBold", 8)
        canvas.setFillColor(INK)
        canvas.drawString(MARGIN, PAGE_H - 35, "XJTU VENUE GENIUS")
        canvas.setFont("Manual", 8)
        canvas.setFillColor(MUTED)
        page = self.data["pages"][min(doc.page - 1, len(self.data["pages"]) - 1)]
        canvas.bookmarkPage(f"page-{doc.page}")
        canvas.addOutlineEntry(page["title"], f"page-{doc.page}", level=0)
        canvas.drawRightString(PAGE_W - MARGIN, PAGE_H - 35, page["eyebrow"])
        canvas.setStrokeColor(LINE)
        canvas.line(MARGIN, 30, PAGE_W - MARGIN, 30)
        canvas.setFont("Manual", 7.5)
        canvas.drawString(MARGIN, 17, self.data["edition"])
        canvas.drawRightString(PAGE_W - MARGIN, 17, f"{doc.page:02d} / {len(self.data['pages']):02d}")
        canvas.restoreState()


def make_paragraph(text: str, style: ParagraphStyle) -> Paragraph:
    return Paragraph(escape(text).replace("\n", "<br/>"), style)


def render_blocks(blocks: list[dict], st: dict) -> list:
    out = []
    p = lambda text, style="body": make_paragraph(text, st[style])
    for b in blocks:
        kind = b["type"]
        if kind in ("text", "small", "heading"):
            out.append(p(b["text"], {"text": "body", "small": "small", "heading": "heading"}[kind]))
        elif kind == "figure":
            from PIL import Image as PILImage
            path = SOURCE.parent / b["path"]
            with PILImage.open(path) as img:
                width, height = img.size
            scale = min(CONTENT_W / width, b.get("maxHeight", 270) / height)
            figure = Image(str(path), width=width * scale, height=height * scale, hAlign="CENTER")
            out.extend([figure, p(b["caption"], "small"), Spacer(1, 8)])
        elif kind in ("table", "catalog"):
            widths = b.get("widths", [0.14, 0.23, 0.63])
            vertical_padding = b.get("verticalPadding", 6 if kind == "catalog" else 8)
            rows = [[p(text, "tableHeader" if i == 0 else "table") for text in row]
                    for i, row in enumerate(b["rows"])]
            t = Table(rows, colWidths=[CONTENT_W * w for w in widths], repeatRows=1, hAlign="LEFT")
            t.setStyle(TableStyle([
                ("BACKGROUND", (0, 0), (-1, 0), BLUE),
                ("ROWBACKGROUNDS", (0, 1), (-1, -1), [colors.white, PALE]),
                ("VALIGN", (0, 0), (-1, -1), "TOP"),
                ("LEFTPADDING", (0, 0), (-1, -1), 9),
                ("RIGHTPADDING", (0, 0), (-1, -1), 9),
                ("TOPPADDING", (0, 0), (-1, -1), vertical_padding),
                ("BOTTOMPADDING", (0, 0), (-1, -1), vertical_padding),
                ("LINEBELOW", (0, -1), (-1, -1), .6, LINE),
            ]))
            out.extend([t, Spacer(1, 8)])
        elif kind in ("callout", "hero", "summary"):
            if kind == "hero":
                background, border = BLUE, BLUE
                content = [p(b["title"], "heroTitle"), p(b["text"], "heroBody")]
                padding = 18
            else:
                amber = b.get("tone") == "amber"
                background = colors.HexColor("#FFF7E8" if amber else "#EEF5FF")
                border = colors.HexColor("#F0C273" if amber else "#9BB8EB")
                content = ([p(b["title"], "boxTitle")] if b.get("title") else []) + [p(b["text"], "boxBody")]
                padding = 13
            t = Table([[content]], colWidths=[CONTENT_W])
            t.setStyle(TableStyle([
                ("BACKGROUND", (0, 0), (-1, -1), background),
                ("BOX", (0, 0), (-1, -1), .5, border),
                ("LEFTPADDING", (0, 0), (-1, -1), padding),
                ("RIGHTPADDING", (0, 0), (-1, -1), padding),
                ("TOPPADDING", (0, 0), (-1, -1), padding),
                ("BOTTOMPADDING", (0, 0), (-1, -1), padding),
            ]))
            out.extend([t, Spacer(1, 10)])
        elif kind == "steps":
            rows = [[p(f"{i+1:02d}", "stepNumber"), p(text, "step")] for i, text in enumerate(b["items"])]
            t = Table(rows, colWidths=[28, CONTENT_W - 28])
            t.setStyle(TableStyle([
                ("VALIGN", (0, 0), (-1, -1), "TOP"),
                ("LEFTPADDING", (0, 0), (-1, -1), 0),
                ("RIGHTPADDING", (0, 0), (-1, -1), 7),
                ("TOPPADDING", (0, 0), (-1, -1), 3),
                ("BOTTOMPADDING", (0, 0), (-1, -1), 10),
            ]))
            out.extend([t, Spacer(1, 4)])
        elif kind == "slots":
            out.append(p(b["title"], "heading"))
            t = Table([[p(x, "chip") for x in b["items"]]], colWidths=[CONTENT_W / len(b["items"])] * len(b["items"]))
            t.setStyle(TableStyle([
                ("BACKGROUND", (0, 0), (-1, -1), colors.HexColor("#EEF2FF")),
                ("BOX", (0, 0), (-1, -1), .6, colors.HexColor("#B6C7ED")),
                ("INNERGRID", (0, 0), (-1, -1), .6, colors.HexColor("#B6C7ED")),
                ("TOPPADDING", (0, 0), (-1, -1), 13),
                ("BOTTOMPADDING", (0, 0), (-1, -1), 13),
            ]))
            out.extend([t, p(b["caption"], "small"), Spacer(1, 8)])
        elif kind == "flow":
            out.append(p(b["title"], "heading"))
            items = b["items"]
            t = Table([[p(f"{i+1:02d}\n{x}", "flow") for i, x in enumerate(items)]],
                      colWidths=[CONTENT_W / len(items)] * len(items))
            t.setStyle(TableStyle([
                ("BACKGROUND", (0, 0), (-1, -1), colors.HexColor("#EAF7F6")),
                ("INNERGRID", (0, 0), (-1, -1), .5, colors.HexColor("#B0D8D5")),
                ("BOX", (0, 0), (-1, -1), .5, colors.HexColor("#B0D8D5")),
                ("VALIGN", (0, 0), (-1, -1), "MIDDLE"),
                ("TOPPADDING", (0, 0), (-1, -1), 12),
                ("BOTTOMPADDING", (0, 0), (-1, -1), 12),
            ]))
            out.extend([t, Spacer(1, 10)])
        else:
            raise ValueError(f"Unknown block type: {kind}")
    return out


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--output", type=Path, default=ROOT / "XJTU-Venue-Genius-使用说明书.pdf")
    parser.add_argument("--font")
    parser.add_argument("--bold-font")
    parser.add_argument("--render", type=Path, help="Render PNGs/contact sheets to this directory")
    args = parser.parse_args()
    pdfmetrics.registerFont(TTFont("Manual", str(font_path(args.font)), subfontIndex=0))
    pdfmetrics.registerFont(TTFont("ManualBold", str(font_path(args.bold_font, True)), subfontIndex=0))
    pdfmetrics.registerFontFamily("Manual", normal="Manual", bold="ManualBold", italic="Manual", boldItalic="ManualBold")
    data = json.loads(SOURCE.read_text(encoding="utf-8"))
    st = styles()
    story = []
    for i, page in enumerate(data["pages"]):
        if i:
            story.append(PageBreak())
        story.extend([make_paragraph(page["title"], st["title"]), make_paragraph(page["subtitle"], st["subtitle"])])
        story.extend(render_blocks(page["blocks"], st))
    args.output.parent.mkdir(parents=True, exist_ok=True)
    ManualDoc(args.output, data).build(story)
    from pypdf import PdfReader
    reader = PdfReader(str(args.output))
    if len(reader.pages) != len(data["pages"]):
        raise RuntimeError(f"Unexpected overflow: {len(reader.pages)} pages, expected {len(data['pages'])}")
    extracted = "\n".join(page.extract_text() for page in reader.pages)
    for phrase in ["安装与升级", "统一身份认证", "手机短信", "立即预订", "自动付款", "核对订单并更新进度", "分单补齐", "18:01-19:00"]:
        if phrase not in extracted:
            raise RuntimeError(f"Missing extracted text: {phrase}")
    if args.render:
        import pypdfium2
        from PIL import Image, ImageDraw
        args.render.mkdir(parents=True, exist_ok=True)
        rendered = pypdfium2.PdfDocument(str(args.output))
        thumbs = []
        for i, page in enumerate(rendered):
            img = page.render(scale=1.3).to_pil().convert("RGB")
            img.save(args.render / f"page-{i+1:02d}.png")
            thumb = img.copy()
            thumb.thumbnail((357, 505))
            thumbs.append(thumb)
        for batch in range(0, len(thumbs), 4):
            sheet = Image.new("RGB", (754, 1050), "#E5EAF1")
            for k, thumb in enumerate(thumbs[batch:batch+4]):
                x, y = 10 + (k % 2) * 377, 10 + (k // 2) * 525
                sheet.paste(thumb, (x, y))
                ImageDraw.Draw(sheet).text((x + 5, y + 506), f"Page {batch+k+1}", fill="#334155")
            sheet.save(args.render / f"contact-{batch//4+1:02d}.png")
        (args.render / "extracted.txt").write_text(extracted, encoding="utf-8")
    print(f"Built {args.output} ({len(reader.pages)} pages, {args.output.stat().st_size:,} bytes)")


if __name__ == "__main__":
    main()
