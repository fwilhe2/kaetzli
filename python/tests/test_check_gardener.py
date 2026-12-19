"""tools/check-gardener.py, with Gardener's API, template and registry faked."""

from __future__ import annotations

import json
import shutil

import pytest

from kaetzli import repo
from kaetzli.boot import gardener as boot_gardener
from kaetzli.updates import gardener, kubernetes_lock

OLD = "sha256:" + "1" * 64
NEW = "sha256:" + "2" * 64


MINORS = ["1.36", "1.37"]


def version_go(minors):
    """Gardener's pkg/utils/validation/kubernetesversion/version.go, as far as it matters."""
    listed = "".join(f'\t"{m}",\n' for m in minors)
    return (
        "package kubernetesversion\n\n"
        "// SupportedVersions is the list of supported Kubernetes versions ...\n"
        f"var SupportedVersions = []string{{\n{listed}}}\n\n"
        'const EnvExperimentalDisableKubernetesVersionCheck = "EXPERIMENTAL_..."\n'
    )


class FakeHttp:
    def __init__(self, tag="v1.154.6", digests=None, minors=None):
        self.tag = tag
        self.digests = digests or {}
        self.minors = minors or {}

    def github(self, url):
        assert url == gardener.RELEASES
        return json.dumps({"tag_name": self.tag})

    def get(self, url):
        version = url.split("/gardener/gardener/")[1].split("/")[0]
        if url == gardener.SUPPORTED.format(version):
            return version_go(self.minors.get(version, MINORS))
        assert url == gardener.TEMPLATE.format(version)
        return f"template of {version}\n"

    def header(self, url, name, accept):
        assert name == "Docker-Content-Digest" and accept == gardener.INDEX
        return self.digests[url.rsplit("/", 1)[1]]


def render(template, image):
    return f"{template}image={image}\n"


@pytest.fixture
def root(tmp_path):
    (tmp_path / "test").mkdir()
    (tmp_path / boot_gardener.PIN).write_text(
        f'# pin\nVERSION="v1.0.0"\nNODE_AGENT_DIGEST="{OLD}"\n'
        f'KUBERNETES_MINORS="{" ".join(MINORS)}"\n'
    )
    image = boot_gardener.image("v1.0.0", OLD)
    (tmp_path / boot_gardener.INIT).write_text(render("template of v1.0.0\n", image))
    return tmp_path


def test_up_to_date_is_no_update(root, capsys):
    assert gardener.main(["--json"], root, FakeHttp(tag="v1.0.0"), render) == 0
    assert capsys.readouterr().out == "[]\n"


def test_a_newer_release_is_an_update_of_its_own_kind(root, capsys):
    assert gardener.main(["--json"], root, FakeHttp(tag="v1.10.0"), render) == 0
    (entry,) = json.loads(capsys.readouterr().out)
    assert entry == {
        "package": "gardener",
        "kind": "gardener",
        "current": "v1.0.0",
        "latest": "v1.10.0",
        "url": "https://github.com/gardener/gardener/releases/tag/v1.10.0",
    }


def test_verify_passes_what_bump_wrote(root):
    http = FakeHttp(digests={"v1.0.0": OLD})
    assert gardener.main(["verify"], root, http, render) == 0


def test_verify_names_a_hand_edited_init_sh(root, capsys):
    with open(root / boot_gardener.INIT, "a") as f:
        f.write("# edited\n")
    assert gardener.main(["verify"], root, FakeHttp(digests={"v1.0.0": OLD}), render) == 1
    assert (
        "test/gardener-init.sh is not Gardener's init.tpl.sh at v1.0.0" in capsys.readouterr().err
    )


def test_verify_names_a_moved_tag(root, capsys):
    assert gardener.main(["verify"], root, FakeHttp(digests={"v1.0.0": NEW}), render) == 1
    err = capsys.readouterr().err
    assert f"NODE_AGENT_DIGEST is {OLD}, but node-agent:v1.0.0 is {NEW}" in err
    # The render is made with the registry's digest, so it is named wrong too.
    assert "test/gardener-init.sh is not" in err


def test_verify_names_minors_that_are_not_the_release_s(root, capsys):
    http = FakeHttp(digests={"v1.0.0": OLD}, minors={"v1.0.0": ["1.36", "1.37", "1.38"]})
    assert gardener.main(["verify"], root, http, render) == 1
    assert (
        "KUBERNETES_MINORS is 1.36 1.37, but Gardener v1.0.0 supports 1.36 1.37 1.38"
        in capsys.readouterr().err
    )


def test_bump_moves_all_four_and_keeps_the_comments(root):
    minors = {"v1.1.0": ["1.38", "1.37"]}  # upstream's order is not ours to trust
    http = FakeHttp(digests={"v1.1.0": NEW}, minors=minors)
    assert gardener.main(["bump", "v1.1.0"], root, http, render, kubernetes="1.37.4") == 0
    assert boot_gardener.pinned(root) == ("v1.1.0", NEW)
    assert kubernetes_lock.pin(root) == ("v1.1.0", ["1.37", "1.38"])
    assert (root / boot_gardener.PIN).read_text().startswith("# pin\n")
    image = boot_gardener.image("v1.1.0", NEW)
    assert (root / boot_gardener.INIT).read_text() == render("template of v1.1.0\n", image)
    assert gardener.main(["verify"], root, http, render) == 0


def test_bump_refuses_a_release_that_drops_our_kubernetes(root, capsys):
    before = (root / boot_gardener.PIN).read_text()
    http = FakeHttp(digests={"v1.1.0": NEW}, minors={"v1.1.0": ["1.38", "1.39"]})
    assert gardener.main(["bump", "v1.1.0"], root, http, render, kubernetes="1.37.4") == 1
    assert (
        "not bumped: packages/kubernetes is 1.37.4, but Gardener v1.1.0 (test/gardener.env) "
        "supports 1.38 1.39" in capsys.readouterr().err
    )
    assert (root / boot_gardener.PIN).read_text() == before


def test_lock_passes_a_supported_minor(root, capsys):
    assert gardener.main(["lock"], root, FakeHttp(), render, kubernetes="1.36.2") == 0
    assert capsys.readouterr().out == "kubernetes 1.36.2: a minor Gardener v1.0.0 supports\n"


def test_lock_names_a_kubernetes_newer_than_gardener(root, capsys):
    assert gardener.main(["lock"], root, FakeHttp(), render, kubernetes="1.38.0") == 1
    assert capsys.readouterr().err == (
        "error: packages/kubernetes is 1.38.0, but Gardener v1.0.0 (test/gardener.env) "
        "supports 1.36 1.37: hold kubernetes at 1.37.x until a Gardener release supports "
        "1.38 (./tools/check-gardener.py bump)\n"
    )


def test_lock_names_a_minor_gardener_dropped(root):
    assert gardener.main(["lock"], root, FakeHttp(), render, kubernetes="1.35.9") == 1


def test_lock_does_not_take_a_patch_for_a_minor():
    # 1.3 is not 1.37's prefix: minors compare whole.
    assert kubernetes_lock.check("1.3.7", "v1.0.0", ["1.37"]) != []
    assert kubernetes_lock.check("1.37.0", "v1.0.0", ["1.37"]) == []


def test_a_pin_without_minors_is_an_error(root):
    (root / boot_gardener.PIN).write_text('VERSION="v1.0.0"\nKUBERNETES_MINORS=""\n')
    with pytest.raises(ValueError, match="KUBERNETES_MINORS is '', not a list of minors"):
        kubernetes_lock.pin(root)


def test_supported_versions_missing_upstream_is_an_error():
    class Moved(FakeHttp):
        def get(self, url):
            return "package kubernetesversion\n"

    with pytest.raises(ValueError, match="no SupportedVersions"):
        gardener.supported("v1.0.0", Moved())


def test_the_committed_kubernetes_is_a_minor_the_committed_gardener_supports():
    (kubernetes,) = repo.env_get("kubernetes", "VERSION")
    assert kubernetes_lock.check(kubernetes, *kubernetes_lock.pin()) == []


def test_bump_refuses_what_is_not_a_tag(root):
    assert gardener.main(["bump", "1.1.0"], root, FakeHttp(), render) == 2


def test_the_committed_pin_and_render_agree():
    version, digest = boot_gardener.pinned()
    assert f'image="{boot_gardener.image(version, digest)}"' in boot_gardener.INIT_SH


@pytest.mark.skipif(not shutil.which("go"), reason="needs go")
def test_go_renders_as_text_template_does():
    template = (
        '{{ if .image -}}\nimage="{{ .image }}"\n{{- else -}}\nno\n{{- end }}\n'
        '{{- if eq .binaryName "gardener-node-agent" }}\n'
        'exec "{{ .binaryDirectory }}/{{ .binaryName }}" --config-dir="{{ .configDir }}"\n'
        "{{- end }}\n"
    )
    assert gardener.go_render(template, "img") == (
        'image="img"\n'
        'exec "/opt/bin/gardener-node-agent" --config-dir="/var/lib/gardener-node-agent"\n'
    )


def test_the_renderer_is_in_the_checkout():
    assert (repo.ROOT / "tools" / "gardener-render.go").is_file()
