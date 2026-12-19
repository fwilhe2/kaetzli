# grind on kaetzli

[grind](https://github.com/fwilhe2/grind) is an office suite for OpenDocument files with a full
command line. This image is kaetzli with that one binary, copied out of grind's published
image: a template for software that already comes as a finished binary. For software that has to
be compiled, see [`examples/nginx`](../nginx/README.md).

```sh
podman build -t localhost/kaetzli-grind -f examples/grind/Containerfile examples/grind
```

`docker build` works the same way. The image adds the grind executable to the kaetzli base;
its size depends on the selected grind and kaetzli images.

## Use

The image starts `grind` in `/work`, so mount a folder there:

```sh
podman run --rm -v "$PWD":/work:z localhost/kaetzli-grind sheet new budget.fods
podman run --rm -v "$PWD":/work:z localhost/kaetzli-grind sheet set budget.fods A1 21
podman run --rm -v "$PWD":/work:z localhost/kaetzli-grind sheet set budget.fods A2 '=[.A1]*2'
podman run --rm -v "$PWD":/work:z localhost/kaetzli-grind sheet export-csv budget.fods
```

kaetzli has bash and coreutils, so a script over many files runs in the image too. This makes a
PDF of every text document in the folder:

```sh
podman run --rm -v "$PWD":/work:z --entrypoint bash localhost/kaetzli-grind \
  -c 'for f in *.fodt; do grind text export-pdf "$f" "${f%.fodt}.pdf"; done'
```

With rootless Podman the files written belong to you. With Docker on Linux they belong to root
unless you add `--user "$(id -u):$(id -g)"`.

## Why copying the binary is enough

A binary runs on a glibc at least as new as the one it was built against. grind's is built on
Debian bookworm (glibc 2.36) and needs only glibc and `libgcc_s`, which kaetzli has.

The build runs grind before the image exists: it writes a document and a PDF with every symbol
resolved at load (`LD_BIND_NOW`), so a library or symbol that kaetzli lacks fails the build.

## Adapting it

- **Pin both images by digest** for anything you deploy. `KAETZLI` and `GRIND` are build
  arguments.
- **No `git`, `jq` or package manager.** Copy in what else a script needs, or use a
  distribution's image as the base.
- **Another binary** keeps the structure. If it needs a library kaetzli lacks, bundle it as
  [`examples/nginx`](../nginx/README.md#libraries-kaetzli-does-not-have) does.
