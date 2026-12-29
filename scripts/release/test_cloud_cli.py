import base64
from contextlib import chdir
import io
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
import urllib.error

import cloud_cli as release

COMMIT = "a" * 40
TAG = "v1.2.3-rc.1"


def formula_bytes(version, marker=""):
    marker_line = f"  # {marker}\n" if marker else ""
    return (
        "class AntflyCloud < Formula\n"
        f'  version "{version}"\n'
        f"{marker_line}"
        "end\n"
    ).encode()


class FakeError(Exception):
    response = {"ResponseMetadata": {"HTTPStatusCode": 412}}


class FakeS3:
    def __init__(self):
        self.objects = {}

    def put_object(self, **kwargs):
        assert kwargs["IfNoneMatch"] == "*"
        key = kwargs["Key"]
        if key in self.objects:
            raise FakeError()
        self.objects[key] = kwargs["Body"].read()

    def get_object(self, **kwargs):
        return {"Body": io.BytesIO(self.objects[kwargs["Key"]])}


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.dist = self.root / "dist"
        self.dist.mkdir()
        self.payload = self.root / "payload"
        names = release.filenames(TAG, COMMIT)
        for name in names[:4]:
            (self.dist / name).write_bytes(name.encode())
        (self.dist / "checksums.txt").write_text(
            "".join(
                f"{release.sha256(self.dist / name)}  {name}\n" for name in names[:4]
            )
        )
        (self.dist / "metadata.json").write_text(
            json.dumps(
                {
                    "project_name": "antfly-cloud",
                    "tag": TAG,
                    "version": TAG[1:],
                    "commit": COMMIT,
                }
            )
        )
        self.digest = release.prepare(self.dist, self.payload, TAG, COMMIT)

    def test_formula_pairs_each_platform_with_its_archive(self):
        formula = (self.payload / release.FORMULA).read_text()
        for os_name, platform in (("macos", "Darwin"), ("linux", "Linux")):
            section = formula.split(f"on_{os_name} do")[1].split("\n  end")[0]
            for cpu, arch in (("arm", "arm64"), ("intel", "x86_64")):
                stanza = section.split(f"on_{cpu} do")[1].split("\n    end")[0]
                name = f"antfly-cloud_1.2.3-rc.1_{platform}_{arch}.tar.gz"
                self.assertIn(f'url "https://releases.antfly.io/antfly-cloud/{TAG}/{name}"', stanza)
                self.assertIn(f'sha256 "{release.sha256(self.dist / name)}"', stanza)

    def test_payload_is_bound_to_tag_commit_and_expected_manifest(self):
        names = release.verify_payload(self.payload, TAG, COMMIT, self.digest)
        self.assertEqual(len(names), 7)
        for tag, commit, digest in [
            ("v1.2.3", COMMIT, self.digest),
            (TAG, "b" * 40, self.digest),
            (TAG, COMMIT, "0" * 64),
        ]:
            with (
                self.subTest(tag=tag, commit=commit, digest=digest),
                self.assertRaises(ValueError),
            ):
                release.verify_payload(self.payload, tag, commit, digest)

    def test_rejects_modified_formula_and_unexpected_files(self):
        formula = self.payload / release.FORMULA
        original = formula.read_bytes()
        formula.write_text("tampered")
        with self.assertRaisesRegex(ValueError, "differs from approved"):
            release.verify_payload(self.payload, TAG, COMMIT, self.digest)
        formula.write_bytes(original)
        (self.payload / "artifacts.json").write_text("{}")
        with self.assertRaisesRegex(ValueError, "unexpected files"):
            release.verify_payload(self.payload, TAG, COMMIT, self.digest)

    def test_rejects_archive_corruption_and_symlinks(self):
        archive = self.payload / release.filenames(TAG, COMMIT)[0]
        archive.write_text("corrupt")
        with self.assertRaisesRegex(ValueError, "checksum mismatch"):
            release.verify_payload(self.payload, TAG, COMMIT, self.digest)
        archive.unlink()
        archive.symlink_to(self.dist / archive.name)
        with self.assertRaisesRegex(ValueError, "unsafe release file"):
            release.verify_payload(self.payload, TAG, COMMIT, self.digest)

    def test_rejects_duplicate_checksums_during_prepare(self):
        checksums = self.dist / "checksums.txt"
        checksums.write_text(
            checksums.read_text() + checksums.read_text().splitlines()[0] + "\n"
        )
        with self.assertRaisesRegex(ValueError, "duplicate checksum"):
            release.prepare(self.dist, self.root / "other-payload", TAG, COMMIT)

    def test_uploads_only_public_files_and_retries_without_overwrite(self):
        client = FakeS3()
        names = release.filenames(TAG, COMMIT)
        release.upload_objects(self.payload, names, TAG, client, FakeError)
        self.assertEqual(len(client.objects), 6)
        self.assertTrue(
            all(name.startswith("antfly-cloud/" + TAG + "/") for name in client.objects)
        )
        release.upload_objects(self.payload, names, TAG, client, FakeError)
        key = next(iter(client.objects))
        client.objects[key] = b"different public object"
        with self.assertRaisesRegex(ValueError, "Refusing to overwrite"):
            release.upload_objects(self.payload, names, TAG, client, FakeError)

    def test_prerelease_never_updates_stable_formula(self):
        def forbidden(*args):
            self.fail("RC attempted a GitHub API request")

        release.publish_formula(self.payload, TAG, "test-token", forbidden)

    def test_stable_formula_update_uses_expected_repository_and_blob_sha(self):
        candidate = formula_bytes("1.2.3", "candidate")
        (self.payload / release.FORMULA).write_bytes(candidate)
        calls = []

        def request(path, token, method="GET", payload=None):
            calls.append((path, method, payload))
            if method == "GET":
                return {
                    "sha": "old-blob",
                    "content": base64.b64encode(
                        formula_bytes("1.2.2", "current")
                    ).decode(),
                }
            return {}

        release.publish_formula(self.payload, "v1.2.3", "test-token", request)
        path, method, payload = calls[1]
        self.assertEqual(
            path, "/repos/antflydb/homebrew-taps/contents/Formula/antfly-cloud.rb"
        )
        self.assertEqual(method, "PUT")
        self.assertEqual(payload["branch"], "main")
        self.assertEqual(payload["sha"], "old-blob")
        self.assertEqual(base64.b64decode(payload["content"]), candidate)

    def test_older_retry_cannot_downgrade_newer_stable_formula(self):
        (self.payload / release.FORMULA).write_bytes(formula_bytes("1.2.3"))
        calls = []

        def request(path, token, method="GET", payload=None):
            calls.append(method)
            return {
                "sha": "newer-blob",
                "content": base64.b64encode(formula_bytes("1.2.4")).decode(),
            }

        with self.assertRaisesRegex(ValueError, "Refusing to downgrade"):
            release.publish_formula(self.payload, "v1.2.3", "test-token", request)
        self.assertEqual(calls, ["GET"])

    def test_formula_version_comparison_uses_numeric_semver_order(self):
        (self.payload / release.FORMULA).write_bytes(formula_bytes("1.9.0"))

        def request(path, token, method="GET", payload=None):
            self.assertEqual(method, "GET")
            return {
                "sha": "newer-blob",
                "content": base64.b64encode(formula_bytes("1.10.0")).decode(),
            }

        with self.assertRaisesRegex(ValueError, "from 1.10.0 to 1.9.0"):
            release.publish_formula(self.payload, "v1.9.0", "test-token", request)

    def test_conflict_rechecks_and_rejects_newer_formula_before_retry(self):
        (self.payload / release.FORMULA).write_bytes(formula_bytes("1.2.3"))
        calls = []

        def request(path, token, method="GET", payload=None):
            calls.append(method)
            if method == "GET":
                version = "1.2.2" if calls.count("GET") == 1 else "1.2.4"
                return {
                    "sha": "blob-" + version,
                    "content": base64.b64encode(formula_bytes(version)).decode(),
                }
            if calls.count("PUT") > 1:
                self.fail("publisher attempted a second write after the tap advanced")
            error = urllib.error.HTTPError(path, 409, "conflict", {}, None)
            error.close()
            raise error

        with self.assertRaisesRegex(ValueError, "Refusing to downgrade"):
            release.publish_formula(self.payload, "v1.2.3", "test-token", request)
        self.assertEqual(calls, ["GET", "PUT", "GET"])

    def test_identical_formula_retry_is_a_no_op(self):
        candidate = formula_bytes("1.2.3")
        (self.payload / release.FORMULA).write_bytes(candidate)
        calls = []

        def request(path, token, method="GET", payload=None):
            calls.append(method)
            return {
                "sha": "same-blob",
                "content": base64.b64encode(candidate).decode(),
            }

        release.publish_formula(self.payload, "v1.2.3", "test-token", request)
        self.assertEqual(calls, ["GET"])

    def test_equal_formula_version_with_different_content_is_immutable(self):
        (self.payload / release.FORMULA).write_bytes(
            formula_bytes("1.2.3", "candidate")
        )

        def request(path, token, method="GET", payload=None):
            self.assertEqual(method, "GET")
            return {
                "sha": "same-version-blob",
                "content": base64.b64encode(
                    formula_bytes("1.2.3", "different")
                ).decode(),
            }

        with self.assertRaisesRegex(ValueError, "different content"):
            release.publish_formula(self.payload, "v1.2.3", "test-token", request)

    def test_formula_with_unknown_current_version_is_not_overwritten(self):
        (self.payload / release.FORMULA).write_bytes(formula_bytes("1.2.3"))

        def request(path, token, method="GET", payload=None):
            self.assertEqual(method, "GET")
            return {
                "sha": "unknown-version-blob",
                "content": base64.b64encode(
                    b"class AntflyCloud < Formula\nend\n"
                ).decode(),
            }

        with self.assertRaisesRegex(ValueError, "Could not determine"):
            release.publish_formula(self.payload, "v1.2.3", "test-token", request)

    def test_semver_validation(self):
        for tag in ["v0.1.0", "v1.2.3-rc.1", "v1.2.3-rc.1+build.9"]:
            release.identity(tag, COMMIT)
        for tag in [
            "client-v1.2.3",
            "1.2.3",
            "v01.2.3",
            "v1.2.3-01",
            "v1.2.3-rc..1",
            "v../main",
        ]:
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                release.identity(tag, COMMIT)


class RefTests(unittest.TestCase):
    def test_tag_must_resolve_to_checked_out_commit_on_main(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo = root / "source"
            repo.mkdir()

            def git(*args):
                return subprocess.check_output(
                    ["git", *args], cwd=repo, stderr=subprocess.DEVNULL, text=True
                ).strip()

            git("init", "--initial-branch=main")
            git("config", "user.name", "Release test")
            git("config", "user.email", "release-test@example.com")
            (repo / "source.txt").write_text("trusted")
            git("add", ".")
            git("commit", "-m", "trusted main")
            trusted = git("rev-parse", "HEAD")
            git("tag", "-a", "v1.2.3", "-m", "release")
            git("clone", "--bare", str(repo), str(root / "origin.git"))
            git("remote", "add", "origin", str(root / "origin.git"))
            with chdir(repo):
                release.validate_ref("v1.2.3", trusted)
            git("switch", "-c", "unreviewed")
            (repo / "source.txt").write_text("untrusted")
            git("commit", "-am", "not on main")
            untrusted = git("rev-parse", "HEAD")
            git("tag", "v1.2.4")
            git("push", "origin", "refs/tags/v1.2.4")
            with chdir(repo):
                with self.assertRaisesRegex(ValueError, "must belong to main"):
                    release.validate_ref("v1.2.4", untrusted)
                with self.assertRaisesRegex(ValueError, "must match"):
                    release.validate_ref("v1.2.3", trusted)
                # Promotion runs from main, not from the source checkout.
                release.validate_tag("v1.2.3", trusted)
                with self.assertRaisesRegex(ValueError, "must belong to main"):
                    release.validate_tag("v1.2.4", untrusted)
            git("--git-dir", str(root / "origin.git"), "update-ref", "refs/tags/v1.2.3", untrusted)
            with chdir(repo):
                with self.assertRaisesRegex(ValueError, "Live tag and workflow commit must match"):
                    release.validate_tag("v1.2.3", trusted)
            git("--git-dir", str(root / "origin.git"), "update-ref", "-d", "refs/tags/v1.2.3")
            with chdir(repo):
                with self.assertRaisesRegex(ValueError, "Could not fetch live tag"):
                    release.validate_tag("v1.2.3", trusted)


if __name__ == "__main__":
    unittest.main()
