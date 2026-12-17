import runpy
from pathlib import Path
import unittest


installer = runpy.run_path(str(Path(__file__).with_name("install-updater.py")))


class InstallUpdaterTests(unittest.TestCase):
    def test_private_env(self):
        update = installer["set_value"]
        original = b"# private\nKEEP=a=b\nSYNCCAT_VERSION=0.7.12\n"
        changed = update(original, "SYNCCAT_VERSION", "0.7.17")
        self.assertEqual(changed, original.replace(b"0.7.12", b"0.7.17"))
        attached = update(changed, "COMPOSE_FILE", "compose.yaml:compose.update.yaml")
        self.assertEqual(attached, changed + b"COMPOSE_FILE=compose.yaml:compose.update.yaml\n")
        with self.assertRaises(RuntimeError):
            update(original + b"export SYNCCAT_VERSION=1", "SYNCCAT_VERSION", "2")

    def test_match_original_storage(self):
        verify = installer["verify_mounts"]
        live = {"Mounts": [
            {"Type": "volume", "Name": "demo_state", "Destination": "/state", "RW": True},
            {"Type": "bind", "Source": "/nas", "Destination": "/nas-spaces", "RW": True},
        ]}
        mounts = [
            {"type": "volume", "source": "state", "target": "/state"},
            {"type": "bind", "source": "/nas", "target": "/nas-spaces"},
            {"type": "bind", "source": "/socket", "target": "/run/synccat-update", "read_only": True},
        ]
        config = {"services": {"synccat": {"volumes": mounts}}, "volumes": {"state": {"name": "demo_state"}}}
        verify(live, config)
        for key, value in [("source", "/wrong"), ("read_only", True), ("target", "/other")]:
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                verify(live, {**config, "services": {"synccat": {
                    "volumes": [mounts[0], {**mounts[1], key: value}, mounts[2]]}}})
        config["volumes"]["state"]["name"] = "another_state"
        with self.assertRaises(RuntimeError):
            verify(live, config)


if __name__ == "__main__":
    unittest.main()
