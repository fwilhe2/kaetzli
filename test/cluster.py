#!/usr/bin/env python3
# `kaetzli cluster`, end to end: a cluster of the newest release updated to the image under
# test, backed up, deleted and restored, with an app's data (needs KVM).
#
# The code is python/src/kaetzli/boot/cluster.py, run in python/'s venv (python/README.md).
import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1] / "python"))
import launch  # noqa: E402

launch.module("kaetzli.boot.cluster")
