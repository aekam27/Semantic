"""Build redistributable API bundles from a clean checkout using only Go and Python."""

import argparse
import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile


ROOT = Path(__file__).resolve().parents[1]


def run(*args, env=None):
    return subprocess.check_output(args, cwd=ROOT, env=env, text=True).strip()


def notices(dest, env):
    files = [("Go", Path(run("go", "env", "GOROOT", env=env)))]
    modules = run("go", "list", "-deps", "-f",
                  "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}",
                  ".", env=env)
    for line in sorted(set(modules.splitlines())):
        if line:
            name, version, path = line.split(" ", 2)
            files.append((f"{name} {version}", Path(path)))
    with dest.open("wb") as output:
        for name, directory in files:
            if name == "Go":
                paths = [directory / "LICENSE"]
            else:
                paths = sorted(p for p in directory.rglob("*") if p.is_file() and
                               p.name.upper().startswith(("LICENSE", "NOTICE", "THIRD-PARTY-NOTICE")))
            if not paths:
                raise RuntimeError("Missing license for " + name)
            for path in paths:
                output.write(f"\n{name} · {path.relative_to(directory)}\n\n".encode())
                output.write(path.read_bytes())
                output.write(b"\n")


def build(version, commit, system, arch, output):
    env = dict(os.environ, CGO_ENABLED="0", GOOS=system, GOARCH=arch)
    platform = "macOS" if system == "darwin" else "linux"
    name = f"Semantic-{version}-{platform}-{arch}"
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp) / name
        folder.mkdir()
        run("go", "build", "-trimpath", "-buildvcs=false", "-ldflags",
            f"-X main.version={version}+{commit[:12]}", "-o", str(folder / "semantic"), ".", env=env)
        notices(folder / "THIRD-PARTY-NOTICES.txt", env)
        (folder / "COMMIT").write_text(commit + "\n")
        # Never copy local credentials, virtual environments or model caches.
        for file in run("git", "ls-files", "README.md", ".env.example", "compose.yaml",
                        "python_server", "scripts/test_stack.py").splitlines():
            path = folder / file
            path.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / file, path)
        archive = output / (name + ".tar.gz")
        with tarfile.open(archive, "w:gz") as tar:
            tar.add(folder, arcname=name)
        checksum = hashlib.sha256(archive.read_bytes()).hexdigest()
        print(f"{checksum}  {archive.name}", flush=True)
        return f"{checksum}  {archive.name}\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("--target", choices=["darwin", "linux"])
    parser.add_argument("--output", type=Path, default=ROOT / "dist")
    args = parser.parse_args()
    if not re.fullmatch(r"\d+\.\d+\.\d+", args.version):
        parser.error("Provide a release version like 1.0.0")
    if run("git", "status", "--porcelain"):
        parser.error("Use a clean checkout")
    revision = run("git", "rev-parse", "HEAD")
    args.output.mkdir(exist_ok=True, parents=True)
    checksums = [build(args.version, revision, system, arch, args.output)
                 for system, arch in (("darwin", "arm64"), ("linux", "amd64"))
                 if args.target is None or system == args.target]
    (args.output / "SHA256SUMS").write_text("".join(checksums))


if __name__ == "__main__":
    main()
