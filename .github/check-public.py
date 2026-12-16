"""Reject private files and common credential formats without printing their contents."""
import re
import subprocess
from pathlib import PurePosixPath

DOCUMENTS = {
    "README.md", "SECURITY.md", "deploy/README.md",
    "frontend/public/fonts/han-sans-OFL.txt",
    "frontend/public/fonts/source-han-serif-OFL.txt",
    "frontend/public/fonts/source-serif-LICENSE.md",
    "backend/internal/biz/delivery/testdata/README.md",
}
ROOT_FILES = {".dockerignore", ".gitattributes", ".gitignore", "LICENSE", "VERSION"}
CI_FILES = {".github/CODEOWNERS", ".github/check-public.py", ".github/workflows/ci.yml"}
BLOCKED = {".key", ".pem", ".p12", ".pfx", ".sqlite", ".db", ".dump", ".bak",
           ".zip", ".tar", ".gz", ".7z", ".bundle", ".ini", ".log", ".env", ".kdbx"}
DOC_TYPES = {".md", ".mdx", ".rst", ".adoc", ".txt", ".doc", ".docx", ".pdf", ".pptx", ".xlsx"}
CREDENTIAL = re.compile(
    rb"-----BEGIN (?:RSA |EC |OPENSSH |DSA |ENCRYPTED )?PRIVATE KEY-----"
    rb"|\b(?:gh[pousr]_|github_pat_|sk-(?:proj-)?|AKIA|LTAI)[\w-]{16,}"
    rb"|\b(?:postgres(?:ql)?|redis|https?)://[^/\s:@]+:[^/\s@$]+@"
    rb"|\beyJ[\w-]{16,}\.[\w-]{10,}\.[\w-]{16,}"
    rb"|(?m:^[ \t]*(?:export[ \t]+)?(?:\w+_)?(?:API_KEY|PASSWORD|TOKEN|SECRET|ACCESS_KEY_ID)[ \t]*=[ \t]*['\"]?[A-Za-z0-9_+/.-]{12,})"
)
EMAIL = re.compile(rb"[\w.%+-]+@(?:[\w-]+\.)+[A-Za-z]{2,}")
EXAMPLE = re.compile(rb"@(?:users\.noreply\.github\.com|github\.com|example\.(?:com|org|net)|[\w.-]+\.(?:invalid|test|example))$", re.I)


def git(*args):
    return subprocess.check_output(["git", *args])


def allowed(path):
    p = PurePosixPath(path)
    if path in DOCUMENTS or path in ROOT_FILES or path in CI_FILES or path == "backend/configs/.env.example":
        return True
    if p.parts[0] not in {"backend", "frontend", "migration", "deploy"}:
        return False
    if any(part.lower() in {"docs", "private", ".ssh", ".git", "node_modules", "env"} for part in p.parts):
        return False
    if path == "deploy/compose.local.yaml":
        return False
    if path.startswith("frontend/public/") and path not in {"frontend/public/favicon.svg", "frontend/public/fonts/source-serif-4-roman.woff2"}:
        return False
    if path.startswith("frontend/src/assets/login-") and p.name != "login-jiuzhaigou-book.webp":
        return False
    name = p.name.lower()
    return (p.suffix.lower() not in BLOCKED | DOC_TYPES and ".env" not in name
            and ".private." not in name and name not in {"id_rsa", "id_ed25519", ".npmrc", ".netrc"})


def check():
    if git("rev-parse", "--is-shallow-repository").strip() != b"false":
        raise SystemExit("Full history required.")
    # Check every historical pathname, including aliases of the same object.
    entries = git("log", "HEAD", "--format=", "--name-only", "--no-renames", "-m", "-z").split(b"\0")
    if any(not allowed(p.decode("utf-8", "surrogateescape")) for p in set(entries) if p):
        raise SystemExit("Remove unexpected or private files before publishing.")
    objects = git("rev-list", "--objects", "--no-object-names", "HEAD").splitlines()
    with subprocess.Popen(["git", "cat-file", "--batch"], stdin=subprocess.PIPE, stdout=subprocess.PIPE) as cat:
        for oid in objects:
            cat.stdin.write(oid + b"\n")
            cat.stdin.flush()
            _, kind, size = cat.stdout.readline().split()
            data = cat.stdout.read(int(size))
            assert cat.stdout.read(1) == b"\n"
            if kind == b"tree":
                continue
            if kind == b"commit":
                header, data = data.split(b"\n\n", 1)
                data += b"\n" + b"\n".join(line for line in header.splitlines()
                                            if line.startswith((b"author ", b"committer ")))
            if CREDENTIAL.search(data) or (b"\0" not in data and any(not EXAMPLE.search(m) for m in EMAIL.findall(data))):
                raise SystemExit("Possible private data found. Review the commit locally.")
        cat.stdin.close()
        if cat.wait():
            raise SystemExit("Could not read the complete history.")
    print("Public file and credential checks passed.")


if __name__ == "__main__":
    check()
