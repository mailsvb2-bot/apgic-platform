"""Prove the exact CI SDK install boundary without touching a real SDK."""
from __future__ import annotations

import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
INSTALLER = ROOT / "tools/android_native_toolchain.sh"

SDKMANAGER = '''
import os,sys,pathlib
root=pathlib.Path(os.environ["ANDROID_SDK_ROOT"])
assert sys.argv[1]=="--sdk_root="+str(root)
package=sys.argv[2]
if package=="--licenses": sys.exit(0)
assert package in ("ndk;27.1.12297006","cmake;3.22.1")
log=root/"install.log"
with log.open("a") as stream: stream.write(package+"\\n")
kind,version=package.split(";")
attempt=log.read_text().splitlines().count(package)
dest=root/kind/version
dest.mkdir(parents=True,exist_ok=True)
(dest/"source.properties").write_text("Pkg.Revision = "+version+"\\n")
def executable(path,output):
    path.parent.mkdir(parents=True,exist_ok=True)
    path.write_text("#!/bin/sh\\necho "+output+"\\n")
    path.chmod(0o700)
if kind=="ndk":
    executable(dest/"toolchains/llvm/prebuilt/linux-x86_64/bin/clang","clang version synthetic")
else:
    bad=os.environ["MODE"]=="always-bad" or attempt==1
    cmake=dest/"bin/cmake"
    cmake.parent.mkdir(parents=True,exist_ok=True)
    patch=0 if bad else 1
    import json
    capabilities=json.dumps({"version":{"major":3,"minor":22,"patch":patch,"string":f"3.22.{patch}-g123abc"}})
    cmake.write_text("#!/bin/sh\\nif [ x$1 = x-E ]; then\\n echo '"+capabilities+"'\\nelse\\n echo 'cmake version 3.22."+str(patch)+"-g123abc'\\nfi\\n")
    cmake.chmod(0o700)
    executable(dest/"bin/ninja","1.11.0")
'''

class AndroidNativeToolchainTest(unittest.TestCase):
    def setup_sdk(self, work):
        root=Path(work)/"sdk"
        manager=root/"cmdline-tools/latest/bin/sdkmanager"
        manager.parent.mkdir(parents=True)
        manager.write_text(f"#!{sys.executable}\n"+SDKMANAGER)
        manager.chmod(0o700)
        stubs=Path(work)/"bin"
        stubs.mkdir()
        sleep=stubs/"sleep"
        sleep.write_text("#!/bin/sh\nexit 0\n")
        sleep.chmod(0o700)
        env={**os.environ,"ANDROID_SDK_ROOT":str(root),"MODE":"recover",
             "PATH":str(stubs)+os.pathsep+os.environ["PATH"],
             "GITHUB_ACTIONS":"true","RUNNER_ENVIRONMENT":"github-hosted"}
        return root,env

    def execute(self,env):
        return subprocess.run(["bash",str(INSTALLER)],env=env,capture_output=True,text=True,timeout=10)

    def test_bad_cmake_archive_or_binary_is_replaced_and_exact_version_verified(self):
        with tempfile.TemporaryDirectory() as work:
            root,env=self.setup_sdk(work)
            temp=root/".temp"
            (temp/"PackageOperation01").mkdir(parents=True)
            (temp/"unrelated").mkdir()
            (temp/"unrelated/keep").write_text("preserved")
            result=self.execute(env)
            self.assertEqual(result.returncode,0,result.stderr)
            log=root/"install.log"
            self.assertEqual(log.read_text().splitlines(),["ndk;27.1.12297006","cmake;3.22.1","cmake;3.22.1"])
            self.assertFalse((temp/"PackageOperation01").exists())
            self.assertEqual((temp/"unrelated/keep").read_text(),"preserved")
            self.assertEqual(self.execute(env).returncode,0)
            self.assertEqual(log.read_text().splitlines(),["ndk;27.1.12297006","cmake;3.22.1","cmake;3.22.1"])

    def test_persistent_bad_cmake_is_hard_failure_before_gradle(self):
        with tempfile.TemporaryDirectory() as work:
            root,env=self.setup_sdk(work)
            result=self.execute({**env,"MODE":"always-bad"})
            self.assertNotEqual(result.returncode,0)
            self.assertIn("Failed to install verified Android cmake 3.22.1 after 3 attempts",result.stderr)
            self.assertEqual((root/"install.log").read_text().splitlines().count("cmake;3.22.1"),3)
            self.assertFalse((root/"cmake/3.22.1").exists())

    def test_non_hosted_sdk_is_not_modified(self):
        with tempfile.TemporaryDirectory() as work:
            root,env=self.setup_sdk(work)
            result=self.execute({**env,"RUNNER_ENVIRONMENT":"self-hosted"})
            self.assertEqual(result.returncode,2)
            self.assertFalse((root/"install.log").exists())

    def test_toolchain_precedes_build_and_gate_is_not_weakened(self):
        workflow=(ROOT/".github/workflows/ci.yml").read_text()
        self.assertLess(workflow.index("run: bash tools/android_native_toolchain.sh"),
                        workflow.index("name: Build Android debug artifact"))
        self.assertIn('if ./gradlew assembleDebug --no-daemon --stacktrace',workflow)
        self.assertIn("Prove native capability, lifecycle and Organization/Product journey on Android emulator",workflow)
