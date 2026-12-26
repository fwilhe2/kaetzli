#!/usr/bin/env python3
# Boot the image without an internet and require that it tries to reach nothing on it.
#
# The code is python/src/kaetzli/boot/airgap.py, run in python/'s venv (python/README.md).
import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1] / "python"))
import launch  # noqa: E402

launch.module("kaetzli.boot.airgap")
