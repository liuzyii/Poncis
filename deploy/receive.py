#!/usr/bin/env python3
"""Receive a single bounded release over a forced command. Never run repository scripts from the stream."""
from contextlib import contextmanager
import fcntl
import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

ROOT = Path("/opt/poncis")
LOGS = ROOT / "release-logs"
ACTIVE = ROOT / "active.env"
CONTROL = ROOT / "control" / "run.sh"
CONFIG = ROOT / "shared" / "automation"
LIMIT = 400 * 1024 * 1024


def parse(line):
    fields = line.decode("ascii").strip().split()
    if len(fields) < 4 or len(line) >= 512 or not line.endswith(b"\n"):
        raise ValueError("Invalid release header")
    action, sha, run, size, *images = fields
    if not re.fullmatch("[a-f0-9]{40}", sha) or not re.fullmatch("[0-9]{1,20}", run):
        raise ValueError("Invalid revision")
    if not re.fullmatch("[0-9]{1,7}", size) or int(size) > 2 * 1024 * 1024:
        raise ValueError("Invalid log size")
    if action == "publish":
        if not (len(images) == 2 and images[0].isdecimal() and 0 < int(images[0]) <= LIMIT
                and re.fullmatch("[0-9a-f]{64}", images[1])):
            raise ValueError("Invalid release images")
    elif action != "failure" or images:
        raise ValueError("Invalid release type")
    return sha, run, int(size), images


def receive(stream, output, length):
    digest = hashlib.sha256()
    while length:
        chunk = stream.read(min(length, 256 * 1024))
        if not chunk:
            raise EOFError("Incomplete upload")
        digest.update(chunk)
        output.write(chunk)
        length -= len(chunk)
    return digest.hexdigest()


@contextmanager
def locked():
    with (ROOT / "receive.lock").open("w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield


def apply(manifest, log):
    subprocess.run(["/bin/bash", CONTROL, "prod", "apply"], input=manifest,
                   stdout=log, stderr=subprocess.STDOUT, check=True)


def publish(stream, tmp, images, sha, log):
    size, checksum = images
    if shutil.disk_usage(ROOT).free < 2 * 1024**3:
        raise RuntimeError("Insufficient disk space")
    with (tmp / "images.gz").open("w+b") as archive:
        if receive(stream, archive, int(size)) != checksum or stream.read(1):
            raise ValueError("Invalid transfer digest")
        archive.seek(0)
        subprocess.run(["docker", "load", "--quiet"], stdin=archive, stdout=log,
                       stderr=subprocess.STDOUT, check=True, timeout=240)
    lines = [f"COMMIT={sha}"]
    # The sender and receiver may use different Docker image stores.
    for role in ("backend", "frontend"):
        staged = f"localhost/poncis-build/{role}:{sha}"
        image = subprocess.check_output(["docker", "image", "inspect", "--format", "{{.Id}}", staged],
                                        stderr=log).decode().strip()
        if not re.fullmatch("sha256:[a-f0-9]{64}", image):
            raise ValueError("Invalid local image ID")
        label = '{{index .Config.Labels "org.opencontainers.image.revision"}}'
        if subprocess.check_output(["docker", "image", "inspect", "--format", label, image],
                                   stderr=log).decode().strip() != sha:
            raise ValueError("Unexpected image revision")
        name = f"localhost/poncis/{role}:{image[7:]}"
        subprocess.run(["docker", "tag", image, name], check=True, stderr=log)
        subprocess.run(["docker", "image", "rm", staged], stdout=log, stderr=log)
        lines.append(f"{'APP' if role == 'backend' else 'FRONTEND'}_IMAGE={name}")
    manifest = ("\n".join(lines) + "\n").encode()
    previous = ACTIVE.read_bytes() if ACTIVE.exists() else None
    before = {p: p.read_bytes() for p in CONFIG.glob("*.yaml")}
    try:
        apply(manifest, log)
    except subprocess.CalledProcessError:
        try:
            if previous:
                log.write(b"Restoring previous release.\n")
                apply(previous, log)
        finally:
            for path, data in before.items():
                saved = tmp / path.name
                saved.write_bytes(data)
                saved.chmod(0o644)
                saved.replace(path)
        raise
    if previous:
        # Retrying a revision must not displace the last distinct rollback target.
        rollback = ROOT / "previous.env"
        if previous.startswith(f"COMMIT={sha}\n".encode()):
            previous = rollback.read_bytes() if rollback.exists() else b""
        else:
            old = tmp / "previous.env"
            old.write_bytes(previous)
            old.replace(rollback)
        keep = set((manifest + previous).decode().splitlines())
        refs = subprocess.check_output(["docker", "image", "ls", "--format",
                                        "{{.Repository}}:{{.Tag}}"], stderr=log).decode()
        for ref in refs.splitlines():
            if (re.fullmatch("localhost/poncis/(backend|frontend):[0-9a-f]{64}", ref)
                    and not any(line.endswith("=" + ref) for line in keep)):
                subprocess.run(["docker", "image", "rm", ref], stdout=log, stderr=log)


def main():
    os.umask(0o077)
    stream = sys.stdin.buffer
    sha, run, size, images = parse(stream.readline(512))
    LOGS.mkdir(mode=0o700, exist_ok=True)
    with locked(), tempfile.TemporaryDirectory(dir=ROOT) as tmp:
        with tempfile.NamedTemporaryFile(dir=LOGS, prefix=f"{run}-{sha[:12]}-", suffix=".log",
                                         delete=False, buffering=0) as log:
            for old in sorted(LOGS.glob("*.log"), key=lambda p: p.stat().st_mtime)[:-20]:
                old.unlink()
            receive(stream, log, size)
            log.write(b"\n")
            if images:
                try:
                    publish(stream, Path(tmp), images, sha, log)
                    log.write(b"Release applied.\n")
                except Exception as exc:
                    log.write(f"Release failed: {exc}\n".encode())
                    raise


if __name__ == "__main__":
    main()
