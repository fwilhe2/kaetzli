# Kubernetes cluster at home

`kaetzli cluster` runs a Kubernetes cluster to keep on one Linux host: a control plane and
any number of workers, as virtual machines. It is plain Kubernetes, set up by kubeadm, with
what a home server needs: a pod network, storage, an ingress controller, and metrics.

It needs qemu 8 or newer, KVM and an OpenSSH client, but no root. With two workers, the machines may
take 11.4 GB of RAM (`--workers 1 --worker-mem 2048` for a small host).

```sh
kaetzli cluster up                      # a cluster "home", with two workers
kaetzli cluster kubectl get nodes
kaetzli cluster status
kaetzli cluster ssh worker-1            # a root shell on a node; without one, on the control plane
```

`up` is also how to change it. It makes what is missing, starts what is stopped, and leaves the
rest alone, so it can be run again after an error:

```sh
kaetzli cluster up --workers 4
kaetzli cluster up --worker-mem 8192    # used from each machine's next start
```

All workers are on the same host. They keep apps apart and let an update restart one at a time;
they do not help when the host fails. That is what [backups](#back-up-and-restore) are for.

## Reach your apps

The ingress controller (Traefik) listens on the host's ports 80 and 443, for the whole network.
Give an app an Ingress with a host name, and point that name at the host in your router's DNS or
in `/etc/hosts`:

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: notes
spec:
  rules:
    - host: notes.home.arpa
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: notes, port: {number: 80}}}}
```

Or a route of the [Gateway API](https://gateway-api.sigs.k8s.io/), Ingress's successor. The cluster has one
Gateway, `traefik`, for routes from every namespace, over HTTP and HTTPS:

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: notes
spec:
  parentRefs: [{name: traefik, namespace: traefik}]
  hostnames: [notes.home.arpa]
  rules:
    - backendRefs: [{name: notes, port: 80}]
```

HTTPS has a self-signed certificate either way, which browsers warn about. With routes in the cluster, a
reverse proxy in front has to send the host name in TLS too (nginx: `proxy_ssl_server_name on;`), or
Ingresses answer 421.

Linux reserves ports below 1024 for root. Until you allow them, a new cluster uses 8080 and
8443:

```sh
echo net.ipv4.ip_unprivileged_port_start=80 | sudo tee /etc/sysctl.d/50-unprivileged-ports.conf
sudo sysctl --system
kaetzli cluster up --http 80 --https 443
```

A firewall on the host has to let them in as well (`sudo firewall-cmd --add-service=http
--add-service=https --permanent && sudo firewall-cmd --reload` on Fedora).

For anything that is not HTTP, make a Service of type `NodePort` and publish it:

```sh
kaetzli cluster up --publish 1883:31883 --publish 53:30053/udp
```

Apps see the router's address as the client's, not the real one. Services of type
`LoadBalancer` get no address.

The API listens on this host only. To use `kubectl` from another machine, run
`kaetzli cluster up --api-listen 0.0.0.0`, copy the file `kaetzli cluster kubeconfig` names, and
change the address in it to the host's.

## Dashboard

```sh
kaetzli cluster dashboard               # Headlamp, in the browser
kaetzli cluster dashboard --remove
```

The first time, this installs [Headlamp](https://headlamp.dev) on the control plane. It then opens a tunnel from
this host and prints the address and a token to log in with. The token makes you an administrator for
8 hours; run the command again for a new one. Ctrl-C closes the tunnel. The dashboard stays installed, and
`up` and `update` keep it current. It is not reachable from the network.

## Storage

A PersistentVolumeClaim gets a directory on the disk of the worker its pod runs on
(local-path, as in k3s). The pod is then tied to that worker, and the size asked for is not
enforced. `up --workers` refuses to remove a worker that has volumes. Disks are 64 GB
and sparse; for larger ones pass `--size` to the first `up`, or stop the cluster and run
`kaetzli resize home-worker-1 200G`.

## Update

```sh
kaetzli cluster update
```

This fetches the newest snapshot and upgrades Kubernetes if it has a newer version. It then moves
one machine at a time: drain it, restart it on the new image, wait until it is healthy. Apps
with more than one replica keep running; an app with a volume is away while its worker
restarts. While the control plane and the router restart, the API and all published ports are away for
a moment.

A machine that does not come up goes back to the old image, with its disk as it was, and the
update stops there. Run it again to go on. An update also renews the cluster's certificates,
which last a year, so update at least once in that time. `kaetzli update` does not touch
clusters.

## Back up and restore

```sh
kaetzli cluster backup --to /mnt/nas/backups --keep 7
kaetzli cluster restore /mnt/nas/backups/home-20261228-031500.zip
```

A backup is one file with etcd, the cluster's keys and all volumes. Apps keep running; those with
volumes are paused while what changed during the copy is read, usually for less than a second.
`emptyDir` and `hostPath` data and container images are not in it.

**The file contains private keys and Secrets, unencrypted.** Keep it somewhere safe, and not only
on this host.

`restore` makes the cluster anew, on this host or another, on the same ports if they are free. It
refuses while a cluster of that name exists. For a backup every night, add a line like this to `crontab -e`, with
the path of your launcher:

```
15 3 * * *  $HOME/.local/bin/kaetzli cluster backup --to /mnt/nas/backups --keep 7
```

## Start with the host

A cluster stays off after the host restarts, until you run `kaetzli cluster up`. Shut it down before
the host, with `kaetzli cluster stop`. To have both done for you, on a host with systemd:

```sh
kaetzli cluster up --autostart          # remembered; --no-autostart turns it off
```

This installs a systemd unit of your user (`kaetzli-cluster-home.service`). After a restart, apps can
take a minute to answer again. `kubectl get pods` may then also list the pods from before it as
`Completed` or `Error`; they are only a record.

## Practise on it

The nodes are ordinary kubeadm nodes with root access, so the cluster is suitable for training,
including for the CKA, CKAD, CKS and CKNE exams. Make one beside your real one:

```sh
kaetzli cluster up lab --cni calico --ext debug
kaetzli cluster ssh lab                 # root on the control plane: manifests, etcd, crictl, kubectl
kaetzli cluster ssh lab worker-1        # on a worker
kaetzli cluster snapshot lab clean      # then break something
kaetzli cluster revert lab clean        # and have it back
```

| To practise | Use |
| --- | --- |
| NetworkPolicies | `--cni calico`. The default, flannel, accepts policies and **does not enforce them** |
| Installing a CNI plugin (Cilium, ...) | `--cni none` |
| `kubeadm init`, `join` and a highly available control plane | `--bare`: machines with kubelet, containerd and kubeadm, and nothing done. `10.77.0.1:6443` leads to every API server that is ready |
| Another minor version | `--kubernetes 1.37`, if the snapshot has it. `cluster update lab --kubernetes latest` upgrades it |
| Other ingress and Gateway controllers | `--disable traefik`. If the cluster had Traefik, the Gateway API's definitions stay, and your routes with them |
| Packet captures | `--ext debug`: tcpdump, strace, socat |

What differs from the exams' machines:

- There is no package manager, so a node's kubelet and kubeadm come from its image. The
  `apt-get install kubeadm=...` steps of an upgrade cannot be practised.
- The kernel has no AppArmor. Seccomp works.
- gVisor and Kata Containers are not included.

## How it works

The machines are ordinary ones of the launcher (`kaetzli list`), so `ssh`, `console` and `info`
work on them. The nodes are on a network of their own, `10.77.0.0/24`; a small router machine gives them
their addresses, is their way out, and is the only one with ports on the host. It forwards
published ports to the nodes that are healthy.

The manifests the launcher installs are in `go/internal/cluster/addons/`. A newer launcher brings
newer ones, and applies them at the next `up` or `update`.
