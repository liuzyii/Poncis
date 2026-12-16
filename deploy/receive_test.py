import hashlib
import importlib.util
import io
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location("receiver", Path(__file__).with_name("receive.py"))
receiver = importlib.util.module_from_spec(spec)
spec.loader.exec_module(receiver)
SHA = "a" * 40
ID = "sha256:" + "b" * 64
DIGEST = hashlib.sha256(b"mock").hexdigest()


class ReleaseTests(unittest.TestCase):
    def test_protocol(self):
        header = f"publish {SHA} 1 0 4 {DIGEST}\n".encode()
        self.assertEqual(receiver.parse(header)[3], ["4", DIGEST])
        self.assertEqual(receiver.parse(f"failure {SHA} 42 300\n".encode())[3], [])
        for bad in (header[:-1], header.replace(b"publish", b"unknown"),
                    header.replace(b" 1 ", b" ../ "), header.replace(b" 4 ", b" 999999999 "),
                    header.replace(b" 0 ", b" 9999999 "), header.replace(DIGEST.encode(), b"invalid")):
            with self.assertRaises(ValueError):
                receiver.parse(bad)

    def test_bad_stream_never_loads(self):
        with tempfile.TemporaryDirectory() as root, mock.patch.object(receiver, "ROOT", Path(root)), \
                mock.patch.object(subprocess, "run") as run:
            for content in (b"no", b"bad!", b"mock!"):
                with self.assertRaises((ValueError, EOFError)):
                    receiver.publish(io.BytesIO(content), Path(root), ["4", DIGEST], SHA, io.BytesIO())
            run.assert_not_called()

    def test_retry_preserves_last_distinct_release_and_its_images(self):
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            active = root / "active.env"
            rollback = root / "previous.env"
            tmp = root / "tmp"
            tmp.mkdir()
            old_image = "localhost/poncis/backend:" + "c" * 64
            old = f"COMMIT={'d' * 40}\nAPP_IMAGE={old_image}\n".encode()
            active.write_bytes(old)
            def deploy(manifest, log):
                active.write_bytes(manifest)
            for _ in range(2):
                with mock.patch.multiple(receiver, ROOT=root, CONFIG=root, ACTIVE=active), \
                        mock.patch.object(receiver, "apply", side_effect=deploy), \
                        mock.patch.object(subprocess, "run") as run, \
                        mock.patch.object(subprocess, "check_output",
                                          side_effect=[ID.encode(), SHA.encode()] * 2 + [old_image.encode()]):
                    receiver.publish(io.BytesIO(b"mock"), tmp, ["4", DIGEST], SHA, io.BytesIO())
                    self.assertEqual(rollback.read_bytes(), old)
                    self.assertNotIn(["docker", "image", "rm", old_image],
                                     [call.args[0] for call in run.call_args_list])

    def test_rollback_restores_custom_settings(self):
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            active = root / "active.env"
            active.write_bytes(b"previous")
            (root / "tmp").mkdir()
            config = root / "test.yaml"
            config.write_bytes(b"custom")
            def deploy(manifest, log):
                config.write_bytes(b"default")
                if manifest != b"previous":
                    raise subprocess.CalledProcessError(1, "apply")
            with mock.patch.multiple(receiver, ROOT=root, CONFIG=root, ACTIVE=active), \
                    mock.patch.object(receiver, "apply", side_effect=deploy) as apply, \
                    mock.patch.object(subprocess, "run"), \
                    mock.patch.object(subprocess, "check_output", side_effect=[ID.encode(), SHA.encode()] * 2):
                with self.assertRaises(subprocess.CalledProcessError):
                    receiver.publish(io.BytesIO(b"mock"), root / "tmp", ["4", DIGEST], SHA, io.BytesIO())
                self.assertEqual(apply.call_count, 2)
                self.assertEqual(config.read_bytes(), b"custom")


if __name__ == "__main__":
    unittest.main()
