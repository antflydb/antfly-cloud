#!/usr/bin/env python3
"""Prepare and publish the exact Cloud CLI payload approved by reviewers."""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import urllib.error
import urllib.request

NUMBER = r"(?:0|[1-9][0-9]*)"
PRERELEASE = r"(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
SEMVER = (
    rf"{NUMBER}\.{NUMBER}\.{NUMBER}"
    rf"(?:-{PRERELEASE}(?:\.{PRERELEASE})*)?"
    r"(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?"
)
TAG = re.compile(rf"v{SEMVER}")
FORMULA_VERSION = re.compile(
    rb"""(?m)^[ \t]*version[ \t]+["']([^"']+)["'][ \t]*(?:#.*)?$"""
)
PLATFORMS = ("Darwin_arm64", "Darwin_x86_64", "Linux_arm64", "Linux_x86_64")
FORMULA = "Formula/antfly-cloud.rb"


def identity(tag, commit):
    if not TAG.fullmatch(tag) or not re.fullmatch(r"[0-9a-f]{40}", commit):
        raise ValueError("Expected a v-prefixed SemVer tag and full commit SHA")
    return tag[1:]


def validate_tag(tag, commit):
    identity(tag, commit)
    remote_tag = f"refs/tags/{tag}"
    fetched_tag = "refs/antfly-cloud-release/candidate"
    result = subprocess.run(
        [
            "git",
            "fetch",
            "--no-tags",
            "origin",
            "+refs/heads/main:refs/remotes/origin/main",
            f"+{remote_tag}:{fetched_tag}",
        ],
        capture_output=True,
        text=True,
    )
    if result.returncode:
        raise ValueError(f"Could not fetch live tag {tag} and main: {result.stderr.strip()}")
    actual = subprocess.check_output(
        ["git", "rev-parse", "--verify", f"{fetched_tag}^{{commit}}"], text=True
    ).strip()
    if actual != commit:
        raise ValueError("Live tag and workflow commit must match")
    result = subprocess.run(
        ["git", "merge-base", "--is-ancestor", commit, "refs/remotes/origin/main"]
    )
    if result.returncode:
        raise ValueError("Release commit must belong to main")


def validate_ref(tag, commit):
    identity(tag, commit)
    actual = subprocess.check_output(
        ["git", "rev-parse", "--verify", "HEAD"], text=True
    ).strip()
    if actual != commit:
        raise ValueError("Checked-out source and workflow commit must match")
    validate_tag(tag, commit)


def sha256(path):
    with path.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def filenames(tag, commit):
    version = identity(tag, commit)
    archives = [f"antfly-cloud_{version}_{platform}.tar.gz" for platform in PLATFORMS]
    return archives + ["metadata.json", "checksums.txt", FORMULA]


def verify_contents(root, tag, commit):
    expected = filenames(tag, commit)
    for name in expected:
        if name == FORMULA:
            continue
        path = root / name
        if not path.is_file() or path.is_symlink() or path.parent.is_symlink():
            raise ValueError("Missing or unsafe release file: " + name)
    metadata = json.loads((root / "metadata.json").read_text())
    if any(
        metadata.get(key) != value
        for key, value in {
            "project_name": "antfly-cloud",
            "tag": tag,
            "version": tag[1:],
            "commit": commit,
        }.items()
    ):
        raise ValueError("Release metadata does not match the approved tag and commit")
    checksums = {}
    for line in (root / "checksums.txt").read_text().splitlines():
        fields = line.split()
        if (
            len(fields) != 2
            or fields[1] in checksums
            or not re.fullmatch(r"[0-9a-f]{64}", fields[0])
        ):
            raise ValueError("Malformed or duplicate checksum entry")
        checksums[fields[1]] = fields[0]
    if set(checksums) != set(expected[:4]):
        raise ValueError("Checksums must describe exactly the four expected archives")
    if any(sha256(root / name) != digest for name, digest in checksums.items()):
        raise ValueError("Archive checksum mismatch")
    return checksums


def render_formula(tag, checksums):
    # Keep the existing tap and Linux support without GoReleaser's deprecated brews.
    lines = [
        "class AntflyCloud < Formula",
        '  desc "Command-line tools for Antfly Cloud"',
        '  homepage "https://docs.antfly.io"',
        f'  version "{tag[1:]}"',
        "  license :cannot_represent",
    ]
    for os_name, platform in (("macos", "Darwin"), ("linux", "Linux")):
        lines.extend(["", f"  on_{os_name} do"])
        for cpu, arch in (("arm", "arm64"), ("intel", "x86_64")):
            name = f"antfly-cloud_{tag[1:]}_{platform}_{arch}.tar.gz"
            lines.extend([
                f"    on_{cpu} do",
                f'      url "https://releases.antfly.io/antfly-cloud/{tag}/{name}"',
                f'      sha256 "{checksums[name]}"',
                "    end",
            ])
        lines.append("  end")
    return "\n".join(lines) + """

  def install
    bin.install "antfly-cloud"
    doc.install "README.md", "LICENSE"
    bash_completion.install "completions/antfly-cloud.bash" => "antfly-cloud"
    zsh_completion.install "completions/antfly-cloud.zsh" => "_antfly-cloud"
    fish_completion.install "completions/antfly-cloud.fish"
  end

  test do
    system "#{bin}/antfly-cloud", "version"
  end
end
"""


def prepare(dist, output, tag, commit):
    identity(tag, commit)
    if output.exists():
        raise ValueError("Payload output directory already exists")
    output.mkdir(parents=True)
    names = filenames(tag, commit)
    for name in names:
        if name == FORMULA:
            continue
        source = dist / name
        if source.is_symlink() or not source.is_file():
            raise ValueError("Missing or unsafe build output: " + name)
        dest = output / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(source, dest)
    checksums = verify_contents(output, tag, commit)
    formula = output / FORMULA
    formula.parent.mkdir()
    formula.write_text(render_formula(tag, checksums))
    manifest = {
        "schema": 1,
        "tag": tag,
        "commit": commit,
        "files": {name: sha256(output / name) for name in names},
    }
    (output / "manifest.json").write_text(
        json.dumps(manifest, sort_keys=True, indent=2) + "\n"
    )
    return sha256(output / "manifest.json")


def verify_payload(root, tag, commit, digest):
    identity(tag, commit)
    manifest_path = root / "manifest.json"
    if (
        manifest_path.is_symlink()
        or not re.fullmatch(r"[0-9a-f]{64}", digest)
        or sha256(manifest_path) != digest
    ):
        raise ValueError("Payload manifest differs from the build job output")
    manifest = json.loads(manifest_path.read_text())
    expected = filenames(tag, commit)
    if (
        manifest.get("schema") != 1
        or manifest.get("tag") != tag
        or manifest.get("commit") != commit
        or set(manifest.get("files", {})) != set(expected)
    ):
        raise ValueError("Payload identity or file set mismatch")
    if {
        str(path.relative_to(root))
        for path in root.rglob("*")
        if path.is_file() or path.is_symlink()
    } != set(expected) | {"manifest.json"}:
        raise ValueError("Payload contains unexpected files")
    verify_contents(root, tag, commit)
    if any(sha256(root / name) != manifest["files"][name] for name in expected):
        raise ValueError("Payload file differs from approved manifest")
    return expected


def upload_objects(root, names, tag, client, client_error, bucket="antfly-releases"):
    for name in names:
        if name == FORMULA:
            continue
        key = f"antfly-cloud/{tag}/{name}"
        digest = sha256(root / name)
        try:
            with (root / name).open("rb") as source:
                client.put_object(
                    Bucket=bucket,
                    Key=key,
                    Body=source,
                    IfNoneMatch="*",
                    Metadata={"sha256": digest},
                    ContentType="application/gzip"
                    if name.endswith(".gz")
                    else (
                        "application/json"
                        if name.endswith(".json")
                        else "text/plain; charset=utf-8"
                    ),
                    ContentDisposition=f"attachment;filename={name}",
                )
        except client_error as exc:
            status = exc.response.get("ResponseMetadata", {}).get("HTTPStatusCode")
            code = str(exc.response.get("Error", {}).get("Code"))
            if status not in (409, 412) and code not in (
                "409",
                "412",
                "ConditionalRequestConflict",
                "PreconditionFailed",
            ):
                raise
            remote = client.get_object(Bucket=bucket, Key=key)["Body"]
            try:
                remote_digest = hashlib.file_digest(remote, "sha256").hexdigest()
            finally:
                remote.close()
            if remote_digest != digest:
                raise ValueError(
                    "Refusing to overwrite a different immutable object: " + key
                ) from None
        print("Verified publication: " + key)


def github_request(path, token, method="GET", payload=None):
    request = urllib.request.Request(
        "https://api.github.com" + path,
        method=method,
        data=None if payload is None else json.dumps(payload).encode(),
        headers={
            "Authorization": "Bearer " + token,
            "Accept": "application/vnd.github+json",
            "User-Agent": "antfly-cloud-release",
        },
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.load(response)


def semver_key(version):
    if not re.fullmatch(SEMVER, version):
        raise ValueError("Expected a SemVer version")
    precedence = version.split("+", 1)[0]
    core, separator, prerelease = precedence.partition("-")
    major, minor, patch = (int(part) for part in core.split("."))
    if not separator:
        return major, minor, patch, 1, ()
    identifiers = tuple(
        (0, int(identifier)) if identifier.isdigit() else (1, identifier)
        for identifier in prerelease.split(".")
    )
    return major, minor, patch, 0, identifiers


def formula_version(formula):
    versions = FORMULA_VERSION.findall(formula)
    if len(versions) != 1:
        raise ValueError(
            "Could not determine the current Homebrew formula version; "
            "refusing to overwrite it"
        )
    try:
        declared_version = versions[0].decode("ascii")
        version = (
            declared_version[1:]
            if declared_version.startswith("v")
            else declared_version
        )
        semver_key(version)
    except (UnicodeDecodeError, ValueError):
        raise ValueError(
            "Could not determine the current Homebrew formula version; "
            "refusing to overwrite it"
        ) from None
    return version


def publish_formula(root, tag, token, request=github_request):
    if "-" in tag.split("+", 1)[0]:
        print("Release candidate: stable Homebrew formula update skipped")
        return
    path = "/repos/antflydb/homebrew-taps/contents/" + FORMULA
    formula = (root / FORMULA).read_bytes()
    candidate_version = tag[1:]
    candidate_key = semver_key(candidate_version)
    for attempt in range(3):
        sha = None
        try:
            current = request(path + "?ref=main", token)
            current_formula = base64.b64decode(current["content"])
            if current_formula == formula:
                print("Homebrew formula already matches")
                return
            current_version = formula_version(current_formula)
            current_key = semver_key(current_version)
            if current_key > candidate_key:
                raise ValueError(
                    "Refusing to downgrade stable Homebrew formula from "
                    f"{current_version} to {candidate_version}"
                )
            if current_key == candidate_key:
                raise ValueError(
                    "Refusing to rewrite stable Homebrew formula version "
                    f"{candidate_version} with different content"
                )
            sha = current["sha"]
        except urllib.error.HTTPError as exc:
            if exc.code != 404:
                raise
        payload = {
            "message": "Update antfly-cloud to " + tag,
            "branch": "main",
            "content": base64.b64encode(formula).decode(),
        }
        if sha:
            payload["sha"] = sha
        try:
            request(path, token, "PUT", payload)
            print("Updated stable Homebrew formula to " + tag)
            return
        except urllib.error.HTTPError as exc:
            if exc.code not in (409, 422) or attempt == 2:
                raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "operation", choices=("validate-ref", "validate-tag", "prepare", "verify", "publish")
    )
    parser.add_argument("--tag", required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--dist", type=Path, default=Path("go/dist"))
    parser.add_argument("--payload", type=Path, default=Path("release-payload"))
    parser.add_argument("--manifest-sha256")
    args = parser.parse_args()
    if args.operation == "validate-ref":
        validate_ref(args.tag, args.commit)
    elif args.operation == "validate-tag":
        validate_tag(args.tag, args.commit)
    elif args.operation == "prepare":
        print(prepare(args.dist, args.payload, args.tag, args.commit))
    else:
        names = verify_payload(
            args.payload, args.tag, args.commit, args.manifest_sha256 or ""
        )
        if args.operation == "verify":
            print("Payload tag, commit, manifest, and all file checksums verified")
            return
        import boto3
        from botocore.config import Config
        from botocore.exceptions import ClientError

        client = boto3.client(
            "s3",
            endpoint_url=os.environ["AWS_ENDPOINT_URL"],
            region_name="auto",
            aws_access_key_id=os.environ["AWS_ACCESS_KEY_ID"],
            aws_secret_access_key=os.environ["AWS_SECRET_ACCESS_KEY"],
            config=Config(
                signature_version="s3v4",
                s3={"addressing_style": "path"},
                request_checksum_calculation="when_required",
                response_checksum_validation="when_required",
            ),
        )
        upload_objects(args.payload, names, args.tag, client, ClientError)
        publish_formula(args.payload, args.tag, os.environ["HOMEBREW_TAP_GITHUB_TOKEN"])


if __name__ == "__main__":
    main()
