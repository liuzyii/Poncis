"""Create local, complete Unicode-range webfont partitions from pinned fonts.

Requires fonttools[woff]. Full upstream files live outside the repository;
only the generated browser-sized pieces, CSS, and verification manifest ship.
"""

from __future__ import annotations

import argparse
from collections import Counter, defaultdict
from concurrent.futures import ProcessPoolExecutor, as_completed
from io import BytesIO
import hashlib
import json
from pathlib import Path

from fontTools import subset
from fontTools.ttLib import TTFont


FRONTEND = Path(__file__).resolve().parents[1]
ASSETS = FRONTEND / "src/assets/fonts"
SOURCES = {
    "sc": ("SourceHanSerifSC-VF.otf.woff2", "3b9451444b4a3554ab061a43cb79dc11c72c0dbc381f148c56c542dca9c0a7e3", "Poncis Han Serif SC"),
    "tc": ("SourceHanSerifTC-VF.otf.woff2", "54bf943fc64b3529a2e31c8a591f96bf75187c288bceecbdf30e6a05822425c5", "Poncis Han Serif TC"),
    "jp": ("SourceHanSerif-VF.otf.woff2", "8e7c0bbea734636530f8ecf2cb579f550a9ca4cbc2e95f25c99860897cc13bdf", "Poncis Han Serif JP"),
    "ui": ("poncis-han-sans-ui-2.005R.woff2", "dc38babb0a361cb4c0ac645abfd3351c753dd99eb6853ae419a66a2895537417", "Poncis Han Sans UI"),
}
CRITICAL = "粉本登录概览成员与权限项目集设置站点管理最新项目团队概要漫画翻译工作台创建加入邀请术语表原文校对保存进行中已完成归档导出上传账号密码邮箱任务中心"
BASIC = "的一是在不了有和人这中大为上个国我以要他时来用们生到作地于出就分对成会可主发年动同工也能下过子说种面而方后多定行学法所得经之进着等部度家电力里如水化高自理起小物现然实加量都两体制使从没位内天日心意其但好当点去还因此些想很只与身事把者知正道她更看手里将又果月重问总相间长情给话明世次太老头由三少得回眼后声全开门见听关让再白黑气口走前不相笑才吃住东上头里好像知道什么那个自己现在我们你们他们没有已经怎么为什么可以这里那里这样不能不是喜欢一直还是觉得谢谢抱歉大家时候今天明天最后开始比赛足球学校朋友老师父亲母亲男孩女孩胜负希望一起努力故事世界名字力量地方问题感觉重要原来真正可能为了所有任何其他每次终于突然当然可是但是因此如果所以还是只是也是一定一点一直一些一个一人"
TRADITIONAL = "這個們為時來說國體學會與對從過還開關書畫經愛實戰員裡讓應該點帶樣語譯錄隊團頁條項檔標記補寫說明來源類別儲存處理發現選擇無與萬門東風電長場聲當還進著後話問總間給聽親見頭滿謝歡數據變舊錯須準確應用權限輸入讀取刪除維護轉換結束繼續暫停動態異體字詞讀閱編輯說話運動優秀學校同學畫面關係對話對照說法內容簡體繁體臺灣香港資訊設定檢查檢視作業軟體網路檔案伺服器專案專有名詞對應標準翻譯已儲存待儲存所有來源詳細說明預覽確認選取取消復原建立新增修改邀請成員最新歷史紀錄連結回到團隊書頁"
JAPANESE = "日本語名前文字漫画翻訳原文訳文読取保存編集確認変更取消追加削除校正見出表示開始終了進行完了人物場所時間物品技能事件一覧作品物語世界男女主人公友達先生学校高校大学私君彼彼女僕俺自分皆子供父母兄弟姉妹家族今日明日昨日毎日一二三四五六七八九十百千万年月日時分秒今前後右左上下中大大小多少早遅良悪新古入出口目耳手足声顔心力体気持思知考言話聞見読書食飲走行来帰待勝負試合相手選手部活練習才能努力希望夢好き嫌い本当大切大丈夫一緒何誰彼方此方全部同時場合必要出来事青井葦人小林有吾負試合必勝負け絶対"
_FONT_BYTES: dict[str, bytes] = {}


def sha(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def unicode_ranges(points: set[int]) -> str:
    runs: list[str] = []
    start = previous = -2
    for value in sorted(points):
        if value == previous + 1:
            previous = value
            continue
        if start >= 0:
            runs.append(f"U+{start:X}" if start == previous else f"U+{start:X}-{previous:X}")
        start = previous = value
    if start >= 0:
        runs.append(f"U+{start:X}" if start == previous else f"U+{start:X}-{previous:X}")
    return ",".join(runs)


def variations(font: TTFont) -> set[tuple[int, int]]:
    return {(base, selector) for table in font["cmap"].tables if table.format == 14
            for selector, entries in table.uvsDict.items() for base, _ in entries}


def rename(font: TTFont, family: str, key: str) -> None:
    prefix = family.replace(" ", "") + "-" + key
    values = {1: family, 3: prefix + "-2.003", 4: family, 6: prefix, 16: family,
              21: family, 25: prefix}
    for record in font["name"].names:
        if record.nameID in values:
            record.string = values[record.nameID].encode(record.getEncoding())
    for instance in font["fvar"].instances:
        if instance.postscriptNameID == 65535:
            continue
        for record in font["name"].names:
            if record.nameID == instance.postscriptNameID:
                record.string = (prefix + "-" + str(int(instance.coordinates["wght"]))).encode(record.getEncoding())
    if "CFF2" in font:
        font["CFF2"].cff.fontNames = [prefix]


def build_piece(job: dict) -> dict:
    source = job["decoded"]
    if source not in _FONT_BYTES:
        _FONT_BYTES[source] = Path(source).read_bytes()
    font = TTFont(BytesIO(_FONT_BYTES[source]), recalcTimestamp=False)
    wanted = set(job["points"])
    source_variations = {(base, selector) for base, selector in variations(font) if base in wanted}
    selectors = {selector for _, selector in source_variations}
    options = subset.Options()
    options.flavor = "woff2"
    options.name_IDs = ["*"]
    options.name_languages = ["*"]
    options.glyph_names = True
    options.recalc_timestamp = False
    options.bidi_closure = False
    options.ignore_missing_unicodes = True
    options.layout_features += ["vert", "vrt2"]
    sub = subset.Subsetter(options=options)
    sub.populate(unicodes=wanted | selectors)
    sub.subset(font)
    assert set(font.getBestCmap()) == wanted, (job["locale"], job["key"], "cmap changed")
    assert variations(font) == source_variations, (job["locale"], job["key"], "UVS changed")
    rename(font, job["family"], job["key"])
    font.flavor = "woff2"
    path = Path(job["output"])
    font.save(path)
    check = TTFont(path)
    assert set(check.getBestCmap()) == wanted
    assert variations(check) == source_variations
    assert any(a.axisTag == "wght" and a.minValue == 250 and a.maxValue == 900 for a in check["fvar"].axes)
    data = path.read_bytes()
    return {"locale": job["locale"], "key": job["key"], "file": path.relative_to(ASSETS).as_posix(),
            "bytes": len(data), "sha256": sha(data), "characters": len(wanted),
            "unicode_range": unicode_ranges(wanted), "variation_sequences": len(source_variations)}


def common_points(locale: str, cmap: set[int], frequency: Counter, size: int) -> set[int]:
    if locale == "ui":
        return ({ord(c) for c in frequency} | {ord(c) for c in CRITICAL}) & cmap
    ordered = CRITICAL + (TRADITIONAL if locale == "tc" else JAPANESE if locale == "jp" else "") + BASIC
    ordered += "".join(c for c, _ in frequency.most_common())
    # GB2312 level-one is only a seed for the fast piece; all other characters
    # are still emitted below, so this never restricts accepted user content.
    ordered += b"".join(bytes([row, cell]) for row in range(0xB0, 0xD8)
                        for cell in range(0xA1, 0xFF)).decode("gb2312", errors="ignore")
    han: set[int] = set()
    for char in ordered:
        code = ord(char)
        if code in cmap and 0x3400 <= code <= 0x9FFF:
            han.add(code)
            if len(han) >= size:
                break
    symbols = set(range(0x3000, 0x3040)) | set(range(0xFE10, 0xFE50)) | set(range(0xFF00, 0xFFF0))
    if locale == "jp":
        symbols |= set(range(0x3040, 0x3100)) | set(range(0x31F0, 0x3200))
    if locale == "tc":
        symbols |= set(range(0x3100, 0x3130)) | set(range(0x31A0, 0x31C0))
    return han | (symbols & cmap)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-dir", required=True, type=Path)
    parser.add_argument("--workers", type=int, default=3)
    parser.add_argument("--core-size", type=int, default=1024)
    parser.add_argument("--core-only", action="store_true")
    args = parser.parse_args()
    frequency = Counter(c for p in (FRONTEND / "src").rglob("*")
                        if p.suffix in {".ts", ".tsx"} and ".test." not in p.name and "test" not in p.parts
                        for c in p.read_text(encoding="utf-8") if "\u3400" <= c <= "\u9fff")
    latin = set(TTFont(ASSETS / "source-serif-4-roman.woff2").getBestCmap())
    jobs: list[dict] = []
    metadata: dict[str, dict] = {}
    for locale, (filename, digest, family) in SOURCES.items():
        source = args.source_dir / filename
        if locale == "ui" and not source.exists():
            source = ASSETS / "han-sans-ui.woff2"
        source_data = source.read_bytes()
        assert sha(source_data) == digest, (filename, "upstream hash mismatch")
        font = TTFont(BytesIO(source_data), recalcTimestamp=False)
        original = set(font.getBestCmap())
        desired = original - latin
        folder = ASSETS / ("han-sans-ui" if locale == "ui" else f"han-serif/{locale}")
        folder.mkdir(parents=True, exist_ok=True)
        decoded = args.source_dir / (filename + ".sfnt")
        if not decoded.exists():
            font.flavor = None
            font.save(decoded)
        common = common_points(locale, desired, frequency, args.core_size)
        groups: dict[str, set[int]] = {"common": common}
        if not args.core_only:
            remaining = defaultdict(set)
            for point in desired - common:
                remaining[point // 512 * 512].add(point)
            groups.update({f"u{start:05x}": points for start, points in sorted(remaining.items())})
            covered: set[int] = set()
            for points in groups.values():
                assert not covered & points, "CSS Unicode ranges overlap"
                covered |= points
            assert covered | (original & latin) == original, (locale, "coverage lost")
        metadata[locale] = {"family": family, "source": filename, "source_sha256": digest,
                            "source_bytes": len(source_data), "upstream_characters": len(original),
                            "latin_first_characters": len(original & latin), "mapped_characters": len(desired),
                            "mapped_unicode_sha256": sha(unicode_ranges(desired).encode()),
                            "variation_sequences": len(variations(font)), "pieces": len(groups)}
        for key, points in groups.items():
            jobs.append({"locale": locale, "family": family, "key": key, "points": sorted(points),
                         "decoded": str(decoded), "output": str(folder / f"{key}.woff2")})
    results: list[dict] = []
    print(f"Generating {len(jobs)} font pieces with {args.workers} workers", flush=True)
    with ProcessPoolExecutor(max_workers=args.workers) as pool:
        futures = [pool.submit(build_piece, job) for job in jobs]
        for future in as_completed(futures):
            result = future.result()
            results.append(result)
            if result["key"] == "common" or len(results) % 20 == 0:
                print(f"{len(results)}/{len(jobs)}: {result['locale']}/{result['key']} {result['bytes']} bytes", flush=True)
    initial = sum(r["bytes"] for r in results if r["key"] == "common" and r["locale"] in {"sc", "ui"})
    initial += (ASSETS / "source-serif-4-roman.woff2").stat().st_size
    assert initial < 2 * 1024 * 1024, ("Chinese first-page font budget exceeded", initial)
    print(f"SC initial fonts including UI and Latin: {initial} bytes", flush=True)
    if args.core_only:
        return
    results.sort(key=lambda piece: (piece["locale"], piece["key"]))
    for locale in metadata:
        assert sum(p["characters"] for p in results if p["locale"] == locale) == metadata[locale]["mapped_characters"]
    for filename, locales in [("han-serif.css", {"sc", "tc", "jp"}), ("han-sans-ui.css", {"ui"})]:
        rules = ["/* Generated by scripts/subset_reading_fonts.py; all upstream Unicode coverage is retained. */"]
        for piece in results:
            if piece["locale"] not in locales:
                continue
            rules.append("@font-face {\n"
                         f"  font-family: \"{metadata[piece['locale']]['family']}\";\n"
                         f"  src: url(\"./{piece['file']}\") format(\"woff2\");\n"
                         "  font-style: normal;\n  font-weight: 250 900;\n  font-display: swap;\n"
                         f"  unicode-range: {piece['unicode_range']};\n}}")
        (ASSETS / filename).write_text("\n\n".join(rules) + "\n", encoding="utf-8")
    manifest = {"generator": "subset_reading_fonts.py", "reading_release": "2.003R", "core_han_limit": args.core_size,
                "unicode_block_size": 512, "first_page_font_bytes": initial,
                "faces": metadata, "pieces": results}
    (ASSETS / "font-manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(f"Verified {sum(p['bytes'] for p in results)} bytes across {len(results)} pieces", flush=True)


if __name__ == "__main__":
    main()
