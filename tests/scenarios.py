"""Acceptation du profil standard. Chaque assertion arrête la recette."""
import json
import socket
import time
import urllib.request

from terminal import editing, eventually, require
import platform_checks

BUSY = "busybox:1.37.0@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"


def pod(lab, name, args, node=None, persistent=False):
    spec = {"containers": [{"name": "test", "image": BUSY, "command": ["sh", "-c", args]}],
            "restartPolicy": "Always" if persistent else "Never"}
    if node:
        spec["nodeSelector"] = {"kubernetes.io/hostname": node}
    if persistent:
        spec["volumes"] = [{"name": "data", "persistentVolumeClaim": {"claimName": "data"}}]
        spec["containers"][0]["volumeMounts"] = [{"name": "data", "mountPath": "/data"}]
    obj = {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": name, "labels": {"app": name}}, "spec": spec}
    lab.k("create", "-f", "-", data=json.dumps(obj))
    lab.k("wait", "--for=condition=Ready", "pod/"+name, "--timeout=110s")


def persistence(lab):
    claim = {"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": {"name": "data"},
             "spec": {"accessModes": ["ReadWriteOnce"], "storageClassName": "local-path",
                      "resources": {"requests": {"storage": "64Mi"}}}}
    lab.k("create", "-f", "-", data=json.dumps(claim))
    pod(lab, "disk", "sleep 7200", "worker1", True)
    lab.k("exec", "disk", "--", "sh", "-c", "echo "+lab.tag+" >/data/proof")
    lab.k("delete", "pod", "disk", "--wait=true")
    pod(lab, "disk", "sleep 7200", persistent=True)
    require(lab.k("get", "pod", "disk", "-o", "jsonpath={.spec.nodeName}") == "worker1", "affinité PV")
    readback(lab)


def readback(lab):
    lab.k("wait", "--for=condition=Ready", "pod/disk", "--timeout=110s")
    require(lab.k("exec", "disk", "--", "cat", "/data/proof") == lab.tag, "données du PVC perdues")


def network(lab):
    pod(lab, "source", "sleep 7200", "worker1")
    pod(lab, "target", "echo hello >/tmp/index.html; httpd -f -p 8080 -h /tmp", "worker2")
    lab.k("expose", "pod", "target", "--port=8080")
    ip = lab.k("get", "pod", "target", "-o", "jsonpath={.status.podIP}")
    require(ip.startswith("10.244."), "adresse Calico")
    def allowed():
        return lab.k("exec", "source", "--", "sh", "-c",
                     "wget -T 3 -qO- http://"+ip+":8080/ || echo bloque") == "hello"
    eventually(allowed, 45, "trafic inter-worker")
    lab.k("exec", "source", "--", "nslookup", "target.default.svc.cluster.local")
    require(lab.k("exec", "source", "--", "wget", "-qO-", "-T", "5", "http://target:8080/") == "hello", "ClusterIP")
    policy = {"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": {"name": "deny"},
              "spec": {"podSelector": {"matchLabels": {"app": "target"}}, "policyTypes": ["Ingress"]}}
    lab.k("apply", "-f", "-", data=json.dumps(policy))
    eventually(lambda: not allowed(), 35, "NetworkPolicy sans effet")
    policy["metadata"]["name"] = "allow-source"
    policy["spec"]["ingress"] = [{"from": [{"podSelector": {"matchLabels": {"app": "source"}}}]}]
    lab.k("apply", "-f", "-", data=json.dumps(policy))
    eventually(allowed, 35, "règle d'autorisation sans effet")
    lab.k("delete", "networkpolicy", "allow-source", "deny")
    eventually(allowed, 35, "trafic non rétabli")
    print("DNS, service, trafic entre workers, blocage et rétablissement vérifiés", flush=True)


def http(lab, t):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    t.send(f"kubectl port-forward deployment/web {port}:80\r")
    t.until(f"127.0.0.1:{port} -> 80".encode(), 65)
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(f"http://127.0.0.1:{port}/", timeout=20) as r:
        require(r.status == 200 and b"Welcome to nginx" in r.read(), "réponse Nginx")
    t.interrupt()


def streams(lab, t):
    t.send("kubectl get pods -w\r")
    lab.k("create", "deployment", "web", "--image="+platform_checks.NGINX)
    lab.k("scale", "deployment/web", "--replicas=3")
    lab.k("expose", "deployment", "web", "--port=80")
    lab.k("rollout", "status", "deployment/web", "--timeout=110s")
    t.until(b"Running", 30)
    t.interrupt()
    http(lab, t)
    pod(lab, "stream", "while true; do echo flux; sleep 2; done")
    t.send("kubectl logs -f stream --tail=1\r")
    for _ in range(2):
        t.until(b"flux")
    t.interrupt()
    t.send("kubectl exec -it stream -- sh\r")
    t.until(b"# ")
    t.send("tty\r")
    t.until(b"/dev/pts/")
    t.send("exit\r")
    t.until()
    t.command("k get configmap aucune >out 2>err")
    require("rc=1\n" in t.command("echo rc=$?"), "statut d'erreur perdu")
    require("NotFound" in (lab.cwd/"err").read_text() and not (lab.cwd/"out").stat().st_size, "stderr séparé")
    lines = t.command("(setopt pipefail; k get pod stream -o name | tr '[:lower:]' '[:upper:]')")
    require("POD/STREAM" in lines.splitlines() and "rc=0" in t.command("echo rc=$?").splitlines(),
            "sortie ou statut du tube incorrect")
    editing(t, lab.cwd)
    require("created" in t.command("kubectl apply -f app.yaml"), "application YAML")
    saved = lab.k("get", "cm", "vim-test", "-o", "jsonpath={.metadata.resourceVersion}")
    t.vim("kubectl edit cm vim-test", [":set paste\r", "Godata:\r  cancel: abandon", "\x1b", ":q!\r"])
    require(lab.k("get", "cm", "vim-test", "-o", "jsonpath={.metadata.resourceVersion}") == saved,
            "annulation de kubectl edit")
    lab.k("create", "configmap", "edit-test", "--from-literal=color=cyan123")
    t.vim("kubectl edit cm edit-test", [":%s/cyan123/bleu456/g\r", ":wq\r"])
    require(lab.k("get", "cm", "edit-test", "-o", "jsonpath={.data.color}") == "bleu456", "édition Vim")


def worker_cycle(lab):
    def uid(name):
        return lab.k("get", "node", name, "-o", "jsonpath={.metadata.uid}")

    original = {n: uid(n) for n in ("cp1", "worker1", "worker2")}
    lab.cli("node", "add", "worker3", timeout=1800)
    first = uid("worker3")
    boot = lab.guest("worker3", "cat", "/proc/sys/kernel/random/boot_id")
    lab.cli("node", "restart", "worker3", timeout=900)
    require(lab.guest("worker3", "cat", "/proc/sys/kernel/random/boot_id") != boot, "pas de redémarrage")
    lab.k("wait", "--for=condition=Ready", "node/worker3", "--timeout=110s")
    require(first and uid("worker3") == first, "identité perdue au redémarrage")
    lab.k("drain", "worker3", "--ignore-daemonsets", "--delete-emptydir-data", "--timeout=110s")
    lab.cli("node", "reset", "worker3", data="reset worker3\n", timeout=1800)
    replacement = uid("worker3")
    require(replacement and replacement != first, "worker3 non remplacé")
    require(all(uid(n) == old for n, old in original.items()), "autre nœud remplacé")
    readback(lab)
    lab.k("drain", "worker3", "--ignore-daemonsets", "--delete-emptydir-data", "--timeout=110s")
    lab.cli("node", "remove", "worker3", data="remove worker3\n", timeout=900)
    require(not lab.k("get", "node", "worker3", "--ignore-not-found", "-o", "name"), "retrait")
    print("Ajout, redémarrage, reset ciblé et retrait de worker3 vérifiés", flush=True)


def standard(lab, t):
    platform_checks.ready(lab)
    b = lab.open()
    require("2 session(s)" in lab.cli("status"), "deux sessions")
    t.close()
    time.sleep(7)
    require(all(r["status"] == "Running" for r in lab.inventory()), "arrêt prématuré")
    streams(lab, b)
    network(lab)
    persistence(lab)
    platform_checks.routes(lab)
    platform_checks.admin(lab)
    # Le nom seul ne suffit pas à identifier un objet Node avant une jonction.
    node = {"apiVersion": "v1", "kind": "Node", "metadata": {"name": "worker4"}}
    lab.k("create", "-f", "-", data=json.dumps(node))
    uid = lab.k("get", "node", "worker4", "-o", "jsonpath={.metadata.uid}")
    require("déjà présent" in lab.cli("node", "add", "worker4", expected=1), "adoption de worker4")
    require(not (lab.root/"lima/worker4").exists(), "disque créé malgré le conflit")
    require(lab.k("get", "node", "worker4", "-o", "jsonpath={.metadata.uid}") == uid, "nœud remplacé")
    opts = {"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": {"uid": uid}}
    lab.k("delete", "--raw", "/api/v1/nodes/worker4", "-f", "-", data=json.dumps(opts))
    worker_cycle(lab)
    b.command("echo HISTORIQUE-CKA")
    b.close()
    lab.stopped()
    c = lab.open()
    metrics = lab.k("top", "nodes", "--no-headers")
    require({row.split()[0] for row in metrics.splitlines()} == {"cp1", "worker1", "worker2"}
            and "<unknown>" not in metrics, "métriques absentes à la reprise")
    require("HISTORIQUE-CKA" in c.command("fc -l 1"), "historique absent")
    platform_checks.ready(lab)
    platform_checks.linux(lab)
    readback(lab)
    lab.k("rollout", "status", "deployment/web", "--timeout=110s")
    http(lab, c)
    c.close(hangup=True)
    lab.stopped()
    new = lab.open(reset=True)
    platform_checks.ready(lab)
    for kind, name in [("deployment", "web"), ("pvc", "data")]:
        require(not lab.k("get", kind, name, "--ignore-not-found", "-o", "name"), "reset incomplet")
    require("# final" in (lab.cwd/"app.yaml").read_text(), "reset a touché au YAML")
    new.close()
