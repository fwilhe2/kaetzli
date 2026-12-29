"""tools/upstream.py, release-notes.py and check-updates.py, against a fake web.

The packages are the real ones, read from their env.sh; what upstream "released" is
built from each one's own tarball name and pins, so a version bump changes nothing here.
The bash versions' output was compared live, on every package (python/README.md has
no fixture for a moving target): identical but for the order of glib and glibc, which
the bash glob took from the host's locale.
"""

import json
import lzma
import re

import pytest

from kaetzli import repo
from kaetzli.updates import check, pins, release_notes, upstream
from kaetzli.updates.http import FetchError


class FakeHttp:
    """URL → body, by regex; a HEAD succeeds for any URL in `present`."""

    def __init__(self, pages=None, present=()):
        self.pages = dict(pages or {})
        self.present = set(present)
        self.asked: list[str] = []

    def _find(self, url):
        self.asked.append(url)
        for pattern, body in self.pages.items():
            if re.fullmatch(pattern, url):
                return body
        raise FetchError(f"{url}: HTTP Error 404: Not Found")

    def get(self, url):
        return self._find(url)

    def get_bytes(self, url):
        return self._find(url)

    def github(self, url):
        body = self._find(url)
        return body if isinstance(body, str) else json.dumps(body)

    def exists(self, url):
        return url in self.present


def listing(*names):
    return "\n".join(f'<a href="{n}">{n}</a>  2026-01-01' for n in names)


def packages_xz(*stanzas):
    """A sid Packages.xz holding these stanzas."""
    return lzma.compress("\n\n".join(stanzas).encode())


def sid_gcc(major):
    """sid's gcc metapackage depending on gcc-<major>, as snapshot.debian.org has it."""
    return packages_xz(
        f"Package: gcc\nVersion: 4:{major}.1.0-1\n"
        f"Depends: cpp (>= 4:{major}), gcc-{major} (>= {major}.1.0-1~)",
        f"Package: gcc-{major}\nVersion: {major}.2.0-9",
    )


def bumped(pkg, version, vendor=False):
    """The tarball name the package would have at version."""
    src = upstream.Source.of(pkg, vendor)
    return src.tarball.replace(src.version, version)


@pytest.fixture(autouse=True)
def _root(monkeypatch):
    monkeypatch.chdir(repo.ROOT)


class TestDefaultRegex:
    def test_the_version_becomes_a_group(self):
        rx = upstream.default_regex("coreutils-9.8.tar.xz", "9.8", upstream.NUM)
        m = re.fullmatch(rx, "coreutils-10.0.tar.xz")
        assert m and m[1] == "10.0"
        assert not re.fullmatch(rx, "coreutils-10.0.tar.gz")
        assert not re.fullmatch(rx, "coreutilsX10.0.tar.xz")

    def test_openssh_portable_suffix(self):
        rx = upstream.default_regex("openssh-10.2p1.tar.gz", "10.2p1", upstream.NUM)
        assert re.fullmatch(rx, "openssh-10.3p1.tar.gz")[1] == "10.3p1"


class TestLatest:
    def test_an_index_listing(self):
        src = upstream.Source.of("coreutils")
        names = [bumped("coreutils", v) for v in ("9.1", "999.0", "999.1-rc1", "10.0")]
        http = FakeHttp({re.escape(src.url.rsplit("/", 1)[0] + "/"): listing(*names)})
        assert upstream.latest(src, http) == "999.0"

    def test_nothing_matching_is_an_error(self):
        src = upstream.Source.of("coreutils")
        http = FakeHttp({".*": listing("README")})
        with pytest.raises(upstream.UpstreamError, match="coreutils: found no versions upstream"):
            upstream.latest(src, http)

    def test_an_unreachable_listing_is_an_error(self):
        with pytest.raises(upstream.UpstreamError, match="404"):
            upstream.latest(upstream.Source.of("coreutils"), FakeHttp())

    def test_subdirectories_newest_first_until_one_holds_a_release(self):
        src = upstream.Source.of("kernel")
        major = src.version.split(".")[0]
        nxt = int(major) + 1
        http = FakeHttp({
            re.escape(src.index): listing(f"v{major}.x/", f"v{nxt}.x/", "v2.6/"),
            # the next series' directory holds only a release candidate so far
            re.escape(f"{src.index}v{nxt}.x/"): listing(f"linux-{nxt}.0-rc1.tar.xz"),
            re.escape(f"{src.index}v{major}.x/"): listing(
                f"linux-{major}.9.tar.xz", f"linux-{major}.10.tar.xz", f"linux-{major}.11.tar.xz",
                f"linux-{major}.11.2.tar.xz", f"linux-{major}.11.10.tar.xz",
            ),
        })  # fmt: skip
        # UPSTREAM_IGNORE drops x.y, the first release of a series (CLAUDE.md: from x.y.1)
        assert upstream.latest(src, http) == f"{major}.11.10"

    def test_github_tags_and_releases_with_sed(self):
        src = upstream.Source.of("expat")  # UPSTREAM_SED: R_2_8_2 → 2.8.2
        api = f"https://api.github.com/repos/{src.github}"
        http = FakeHttp({
            re.escape(f"{api}/tags?per_page=100"): [{"name": "R_2_8_2"}, {"name": "R_99_0_0"}],
            re.escape(f"{api}/releases?per_page=100"): [
                {"tag_name": "R_99_1_0", "draft": False, "prerelease": True},
                {"tag_name": "R_99_0_1", "draft": False, "prerelease": False},
                {"tag_name": "R_99_2_0", "draft": True, "prerelease": False},
            ],
        })  # fmt: skip
        assert upstream.latest(src, http) == "99.0.1"

    def test_a_leading_v_is_dropped(self):
        src = upstream.Source.of("strace")
        api = f"https://api.github.com/repos/{src.github}"
        http = FakeHttp({re.escape(f"{api}/tags?per_page=100"): [{"name": "v99.1"}],
                         re.escape(f"{api}/releases?per_page=100"): []})  # fmt: skip
        assert upstream.latest(src, http) == "99.1"

    def test_ignore_is_anchored_as_given(self):
        # shadow's UPSTREAM_IGNORE carries its own ^ and $: ^^[0-9]{8}$$ still matches
        src = upstream.Source.of("shadow")
        assert src.ignore.startswith("^")
        api = f"https://api.github.com/repos/{src.github}"
        http = FakeHttp({re.escape(f"{api}/tags?per_page=100"): [{"name": "20991231"},
                                                                 {"name": "99.0"}],
                         re.escape(f"{api}/releases?per_page=100"): []})  # fmt: skip
        assert upstream.latest(src, http) == "99.0"

    def test_a_number_pattern_of_its_own(self):
        src = upstream.Source.of("tzdata")  # 2026e, from GitHub
        tags = [{"name": v} for v in ("2099b", "2099a", "2099", "2099b-rc")]
        http = FakeHttp({r".*/tags\?.*": tags, r".*/releases\?.*": []})
        assert upstream.latest(src, http) == "2099b"

    @pytest.mark.parametrize("major, expected", [("16", "16.9.0"), ("17", "17.1.0")])
    def test_the_snapshot_major(self, major, expected):
        # gcc's runtime is the builder compiler's major: 17.1 is offered once sid's gcc is
        # gcc-17, not before, and never 18.
        src = upstream.Source.of("gcc")
        assert src.snapshot_major == "gcc"
        http = FakeHttp({
            re.escape(src.index): listing("gcc-16.9.0/", "gcc-17.1.0/", "gcc-18.1.0/"),
            r"http://snapshot\.debian\.org/archive/debian/\d{8}T000000Z/.*/Packages\.xz":
                sid_gcc(major),
        })  # fmt: skip
        assert upstream.latest(src, http) == expected

    def test_no_release_of_the_snapshot_major_is_an_error(self):
        # sid on a development gcc before its release: nothing to offer, said so.
        src = upstream.Source.of("gcc")
        http = FakeHttp({re.escape(src.index): listing("gcc-16.9.0/"),
                         r".*Packages\.xz": sid_gcc(17)})  # fmt: skip
        with pytest.raises(upstream.UpstreamError, match="no release of 17, the major of the"):
            upstream.latest(src, http)

    def test_the_snapshot_without_the_package_is_an_error(self):
        src = upstream.Source.of("gcc")
        http = FakeHttp({re.escape(src.index): listing("gcc-16.9.0/"),
                         r".*Packages\.xz": packages_xz("Package: bash\nVersion: 1")})  # fmt: skip
        with pytest.raises(upstream.UpstreamError, match="no version of gcc"):
            upstream.latest(src, http)

    def test_vendor_without_a_version_of_its_own(self):
        with pytest.raises(upstream.UpstreamError, match="no VENDOR_VERSION"):
            upstream.Source.of("coreutils", vendor=True)

    def test_local_source_has_no_upstream(self):
        with pytest.raises(upstream.UpstreamError, match="fetch: local source, no upstream"):
            upstream.Source.of("fetch")

    def test_package_name(self):
        assert upstream.package_name("packages/bash/") == "bash"
        with pytest.raises(upstream.UpstreamError, match="unknown package 'nope'"):
            upstream.package_name("nope")


class TestReleaseNotes:
    def test_kernel(self):
        assert release_notes.url("kernel", "7.4.1", FakeHttp()) == (
            "https://cdn.kernel.org/pub/linux/kernel/v7.x/ChangeLog-7.4.1"
        )

    def test_github_release_by_normalized_tag(self):
        (gh,) = repo.env_get("expat", "UPSTREAM_GITHUB")
        http = FakeHttp({".*": [
            {"tag_name": "R_99_0_0", "html_url": "https://x/rc", "prerelease": True},
            {"tag_name": "R_99_0_0", "html_url": "https://x/final"},
        ]})  # fmt: skip
        assert release_notes.url("expat", "99.0.0", http) == "https://x/final"
        assert http.asked == [f"https://api.github.com/repos/{gh}/releases?per_page=100"]

    def test_none(self):
        assert release_notes.url("coreutils", "99.0", FakeHttp()) is None
        assert release_notes.url("expat", "99.0.0", FakeHttp()) is None


class TestCheck:
    def test_up_to_date(self):
        src = upstream.Source.of("coreutils")
        http = FakeHttp({".*": listing(src.tarball)})
        r = check.check("coreutils", http)
        assert r.lines == [f"{'coreutils':<12} {src.version:<10} up to date"]
        assert (r.updates, r.failed) == ([], False)

    def test_an_update_is_confirmed_downloadable(self):
        src = upstream.Source.of("coreutils")
        url = check.url_for_version("coreutils", "999.0")
        assert url == src.url.replace(src.version, "999.0")
        http = FakeHttp({".*": listing(bumped("coreutils", "999.0"))}, present=[url])
        r = check.check("coreutils", http)
        assert r.lines == [f"{'coreutils':<12} {src.version:<10} -> {'999.0':<10} {url}"]
        assert r.updates == [{"package": "coreutils", "kind": "version",
                              "current": src.version, "latest": "999.0", "url": url}]  # fmt: skip

    @pytest.mark.parametrize(
        "version", ['1.0"; touch "$SENTINEL', "1.0$(touch $SENTINEL)", "1.0`x`", "1 0", "", "1.0\n"]
    )
    def test_a_version_that_is_not_a_version_is_never_evaluated(self, version, tmp_path,
                                                                monkeypatch):  # fmt: skip
        # It comes from upstream (a tag, a listing) and is written into env.sh for bash to
        # evaluate; the numeric filter in upstream.latest is not what should stop a quote.
        sentinel = tmp_path / "evaluated"
        monkeypatch.setenv("SENTINEL", str(sentinel))
        with pytest.raises(ValueError, match="not a version"):
            check.url_for_version("coreutils", version)
        assert not sentinel.exists()

    def test_an_announced_release_that_is_not_there(self):
        src = upstream.Source.of("coreutils")
        r = check.check("coreutils", FakeHttp({".*": listing(bumped("coreutils", "999.0"))}))
        url = check.url_for_version("coreutils", "999.0")
        assert r.lines == [
            f"{'coreutils':<12} {src.version:<10} ERROR: 999.0 announced but {url}"
            " is not downloadable"
        ]
        assert r.failed and not r.updates

    def test_a_failed_lookup(self):
        r = check.check("coreutils", FakeHttp())
        assert r.lines[0].endswith("ERROR: upstream lookup failed")
        assert r.errors[0].startswith("error: coreutils: ")
        assert r.failed

    def test_local_source(self):
        (version,) = repo.env_get("fetch", "VERSION")
        r = check.check("fetch", FakeHttp())
        assert r.lines == [f"{'fetch':<12} {version:<10} local source, no upstream"]

    def test_follows_and_its_own_vendor_tarball(self):
        version, follows, name, vendor = repo.env_get(
            "linux-tools", "VERSION", "FOLLOWS", "VENDOR_NAME", "VENDOR_VERSION"
        )
        url = check.url_for_version("linux-tools", "99.0", "VENDOR_")
        assert url != check.url_for_version("linux-tools", "99.0")
        http = FakeHttp({".*": listing(bumped("linux-tools", "99.0", vendor=True))}, present=[url])
        r = check.check("linux-tools", http)
        label = f"linux-tools/{name}"
        assert r.lines == [
            f"{'linux-tools':<12} {version:<10} follows {follows}",
            f"{label:<12} {vendor:<10} -> {'99.0':<10} {url}",
        ]
        assert r.updates == [{"package": "linux-tools", "kind": "vendor", "current": vendor,
                              "latest": "99.0", "url": url, "component": name}]  # fmt: skip

    def test_an_unknown_package(self):
        r = check.check("nope", FakeHttp())
        assert r.failed and r.errors == ["error: unknown package 'nope' (no packages/nope/env.sh)"]

    def test_json_is_compact_in_package_order(self, capsys):
        a, b = upstream.Source.of("acl"), upstream.Source.of("attr")
        urls = [check.url_for_version(p, "99.0") for p in ("acl", "attr")]
        http = FakeHttp(
            {
                re.escape(a.url.rsplit("/", 1)[0] + "/"): listing(bumped("acl", "99.0")),
                re.escape(b.url.rsplit("/", 1)[0] + "/"): listing(bumped("attr", "99.0")),
            },
            present=urls,
        )
        assert check.main(["--json", "attr", "acl"], http=http) == 0
        out = capsys.readouterr().out
        assert out.startswith('[{"package":"attr","kind":"version",')
        assert [u["package"] for u in json.loads(out)] == ["attr", "acl"]

    def test_json_names_what_failed_on_stderr(self, capsys):
        # The update workflow reads stdout as JSON and sees only stderr: a failure has to
        # say which package it was there, not only as a bare curl error.
        src = upstream.Source.of("coreutils")
        assert check.main(["--json", "coreutils"], http=FakeHttp()) == 1
        out, err = capsys.readouterr()
        assert out == "[]\n"
        assert f"{'coreutils':<12} {src.version:<10} ERROR: upstream lookup failed" in err

    def test_json_with_nothing_is_an_empty_list(self, capsys):
        src = upstream.Source.of("coreutils")
        assert check.main(["--json", "coreutils"], http=FakeHttp({".*": listing(src.tarball)})) == 0
        assert capsys.readouterr().out == "[]\n"

    def test_an_unknown_option(self, capsys):
        assert check.main(["--nope"]) == 1
        assert "unknown option: --nope" in capsys.readouterr().err


class TestPins:
    """What is pinned outside packages/, which a person bumps."""

    @staticmethod
    def released(name, *tags):
        api = f"https://api.github.com/repos/{pins.PINS[name].github}"
        return FakeHttp({
            re.escape(f"{api}/tags?per_page=100"): [{"name": t} for t in tags],
            re.escape(f"{api}/releases?per_page=100"): [],
        })  # fmt: skip

    def test_every_manifest_is_asked_about(self):
        manifests = {f"cluster/{p.stem}" for p in (repo.ROOT / pins.ADDONS).glob("*.yaml")}
        # The version Traefik is built with, not the newest: TestTheGatewayAPIIsTraefiks.
        follows = {"cluster/gateway-api"}
        assert follows < manifests
        assert manifests - follows == {n for n in pins.PINS if n.startswith("cluster/")}

    def test_every_pin_has_one_version(self):
        for name in pins.PINS:
            assert re.fullmatch(upstream.NUM, pins.pinned(name)), name

    def test_agnhost_is_the_one_our_kubernetes_tests_with(self):
        kubernetes = repo.env_get("kubernetes", "VERSION")[0]
        manifest = """
            configs[AgnhostPrev] = Config{list.PromoterE2eRegistry, "agnhost", "98.0"}
            configs[Agnhost] = Config{list.PromoterE2eRegistry, "agnhost", "97.0"}
        """
        http = FakeHttp({rf".*/kubernetes/v{re.escape(kubernetes)}/test/.*": manifest})
        assert pins.latest("demo/agnhost", "2.0", http) == "97.0"

    def test_nginx_follows_the_stable_series(self):
        listing = "".join(f'<a href="nginx-{v}.tar.gz">' for v in ("1.98.2", "1.98.10", "1.99.1"))
        http = FakeHttp({r"https://nginx\.org/download/": listing})
        assert pins.latest("examples/nginx", "1.30.9", http) == "1.98.10"

    def test_a_manifest_without_the_image_is_an_error(self, tmp_path, monkeypatch):
        (tmp_path / pins.ADDONS).mkdir(parents=True)
        (tmp_path / pins.ADDONS / "headlamp.yaml").write_text("image: x.io/headlamp:latest\n")
        monkeypatch.setattr(repo, "ROOT", tmp_path)
        r = check.check("cluster/headlamp", FakeHttp())
        assert r.failed and "headlamp.yaml" in r.errors[0]

    def test_up_to_date(self):
        current = pins.pinned("cluster/headlamp")
        # A chart's tag and a release candidate are not releases of it.
        http = self.released(
            "cluster/headlamp", f"v{current}", "headlamp-helm-99.0.0", "v99.0.0-rc.1"
        )
        r = check.check("cluster/headlamp", http)
        assert not r.failed and r.lines == [f"cluster/headlamp {current:<10} up to date"]

    def test_a_release_is_a_warning_not_a_json_entry(self, capsys):
        """An entry becomes a pull request through bump-version.sh, which has no such pin."""
        assert (
            check.main(["--json", "cluster/headlamp"], self.released("cluster/headlamp", "v99.0.0"))
            == 0
        )
        out, err = capsys.readouterr()
        assert out == "[]\n"
        assert err.startswith("warning: cluster/headlamp") and "99.0.0" in err
        assert "github.com/kubernetes-sigs/headlamp/releases" in err

    def test_a_release_in_the_text_report(self, capsys):
        assert check.main(["cluster/headlamp"], self.released("cluster/headlamp", "v99.0.0")) == 0
        out, err = capsys.readouterr()
        assert "-> 99.0.0" in out and err == ""

    def test_an_unreachable_upstream_and_an_unknown_name(self):
        assert check.check("cluster/headlamp", FakeHttp()).failed
        assert "unknown pin" in check.check("cluster/nope", FakeHttp()).errors[0]

    def test_they_are_asked_with_the_packages(self, monkeypatch, capsys):
        monkeypatch.setattr(repo, "all_packages", lambda: [])
        assert check.main([], FakeHttp()) == 1
        assert capsys.readouterr().out.count("upstream lookup failed") == len(pins.PINS)
