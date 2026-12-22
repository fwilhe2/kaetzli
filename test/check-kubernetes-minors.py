#!/usr/bin/env python3
# The minor version before packages/kubernetes' keeps a package and an extension of its own:
#
#     ./test/check-kubernetes-minors.py
#
# The code is python/src/kaetzli/kubernetes_minors.py, run in python/'s venv
# (python/README.md).
import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1] / "python"))
import launch  # noqa: E402

launch.module("kaetzli.kubernetes_minors")
