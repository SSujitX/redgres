#!/usr/bin/env python3
"""The links, anchors and pictures of the documents and of the website lead somewhere."""
import re
import subprocess
import unittest
from html import unescape
from pathlib import Path
from urllib.parse import unquote

REPO = Path(__file__).resolve().parents[2]
SITE = REPO / "site"
ON_GITHUB = re.compile(r"https://github\.com/SSujitX/redgres/(?:blob|tree)/master/([\w./-]+)(#[\w-]+)?")


def tracked(*patterns):
    names = subprocess.run(["git", "ls-files", "-z", *patterns], cwd=REPO, check=True, capture_output=True, text=True)
    assert names.stdout, f"git knows no file like {patterns} here"  # else a copy without its history passes
    return [REPO / name for name in names.stdout.split("\0") if name and "testdata" not in name]


def anchors(path):
    """The anchors of a page, the way GitHub makes them out of the headings of a document."""
    text = path.read_text(encoding="utf-8")
    found = set(re.findall(r'\b(?:id|name)="([^"]+)"', text))
    if path.suffix != ".md":
        return found
    seen = {}
    for heading in re.findall(r"^#{1,6} +(.+?)(?: +#+)?$", without_code(text), re.M):
        plain = re.sub(r"!?\[([^]]*)\]\([^)]*\)", r"\1", heading)
        slug = re.sub(r"[^\w\- ]", "", plain.strip().lower()).replace(" ", "-")
        seen[slug] = seen.get(slug, -1) + 1
        found.add(f"{slug}-{seen[slug]}" if seen[slug] else slug)
    return found


def without_code(text):
    return re.sub(r"^( *)(```+|~~~+).*?^\1\2 *$", "", text, flags=re.M | re.S)


def beside(page, name, root):
    """The file that a page means with a path."""
    return root / name[1:] if name.startswith("/") else page.parent / name


def size(path):
    """Width and height of a PNG or a WebP."""
    head = path.read_bytes()[:32]
    if head[:4] != b"RIFF":
        return int.from_bytes(head[16:20], "big"), int.from_bytes(head[20:24], "big")
    if head[12:16] == b"VP8L":
        bits = int.from_bytes(head[21:25], "little")
        return (bits & 0x3FFF) + 1, (bits >> 14 & 0x3FFF) + 1
    assert head[12:16] == b"VP8X", path
    return int.from_bytes(head[24:27], "little") + 1, int.from_bytes(head[27:30], "little") + 1


class Links(unittest.TestCase):
    maxDiff = None

    def leads(self, page, link, root):
        """What is wrong with a link of this page, or nothing."""
        name, _, anchor = unescape(link).partition("#")
        name = unquote(name.partition("?")[0])
        target = beside(page, name, root) if name else page
        if root == SITE and target.is_dir():
            target /= "index.html"
        where = f"{page.relative_to(REPO).as_posix()}: {link}"
        if not target.exists():
            return [f"{where}: no such file"]
        if anchor and target.suffix in (".md", ".html") and unquote(anchor) not in anchors(target):
            return [f"{where}: no such anchor"]
        return []

    def test_documents(self):
        wrong = []
        for page in tracked("*.md"):
            text = re.sub(r"(`+)(?!`).*?\1", "", without_code(page.read_text(encoding="utf-8")))
            links = re.findall(r"\]\(<?([^)\s>]+)", text)
            links += re.findall(r'\b(?:href|src|srcset)="([^"]+)"', text)
            for link in links:
                if not re.match(r"[a-z]+:", link):
                    wrong += self.leads(page, link, REPO)
        self.assertEqual(wrong, [])

    def test_website(self):
        wrong = []
        for page in tracked("site/*.html"):
            for link in re.findall(r'\b(?:href|src|srcset)="([^"]+)"', page.read_text(encoding="utf-8")):
                if not re.match(r"[a-z]+:", link):
                    wrong += self.leads(page, link, SITE)
        self.assertEqual(wrong, [])

    def test_links_to_github(self):
        """The console, the scripts and the website name files of the repository."""
        wrong = []
        for page in tracked("*.html", "*.txt", "*.md", "*.go", "*.ts", "*.tsx", "*.sh", "*.yml"):
            for name, anchor in ON_GITHUB.findall(page.read_text(encoding="utf-8")):
                wrong += [f"{page.name}: {found}" for found in self.leads(REPO / "README.md", name + anchor, REPO)]
        self.assertEqual(wrong, [])

    def test_pictures(self):
        """Each picture comes light and dark, is shown, and has the size that the website keeps free for it."""
        shown = "".join(page.read_text(encoding="utf-8") for page in tracked("README.md", "docs/*.md", "site/*.html"))
        for picture in tracked("docs/images/*", "site/assets/screens/*"):
            other = re.sub(r"-(light|dark)\.", lambda m: "-dark." if m[1] == "light" else "-light.", picture.name)
            self.assertTrue((picture.parent / other).exists(), other)
            self.assertIn(picture.relative_to(SITE if SITE in picture.parents else REPO).as_posix(), shown)
        for page in tracked("site/*.html"):
            for tag in re.findall(r"<(?:img|source)\b[^>]*>", page.read_text(encoding="utf-8")):
                given = dict(re.findall(r'(\w+)="([^"]*)"', tag))
                name = given.get("src") or given["srcset"]
                if "width" not in given:
                    continue
                wide, high = size(beside(page, name, SITE))
                self.assertAlmostEqual(int(given["height"]), int(given["width"]) * high / wide, delta=1, msg=tag)


if __name__ == "__main__":
    unittest.main()
