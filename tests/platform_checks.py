"""Contrôles Linux, routage et cycle de vie des profils optionnels."""
import json
import time

from terminal import Terminal, require, eventually

NGINX = "nginx:alpine@sha256:25a0ee122bb000ec1286aa01f6dd34c8e01fb1a2c730e723398c513093cdc2c8"


def ready(lab):
    require(lab.k("get", "--raw=/readyz") == "ok", "API non prête")
    data = json.loads(lab.k("get", "nodes", "-o", "json"))["items"]
    expected = {"cp1", "worker1", "worker2"}
    if lab.profile == "ha":
        expected.update(["cp2", "cp3"])
    require({n["metadata"]["name"] for n in data} == expected, "inventaire Kubernetes")
    for n in data:
        name = n["metadata"]["name"]
        require(any(c["type"] == "Ready" and c["status"] == "True" for c in n["status"]["conditions"]), name)
        if name.startswith("cp"):
            require(any(t["key"] == "node-role.kubernetes.io/control-plane" and t["effect"] == "NoSchedule"
                        for t in n["spec"]["taints"]), "taint "+name)


def shutdown_scopes(lab, name):
    # Au démarrage, le dernier état Ready peut encore précéder le premier conteneur.
    def loaded():
        scopes = lab.guest(name, "systemctl", "show", "-p", "Before,Conflicts,TimeoutStopUSec",
                           "cri-containerd-*.scope")
        if not scopes:
            return False
        for unit in scopes.split("\n\n"):
            props = dict(row.split("=", 1) for row in unit.splitlines())
            require(props.get("TimeoutStopUSec") == "12s", "délai d'arrêt des conteneurs sur "+name)
            for key in ("Before", "Conflicts"):
                require("shutdown.target" in props[key].split(), "arrêt des conteneurs sur "+name)
        return True
    eventually(loaded, 90, "aucun conteneur sur "+name)


def linux(lab):
    for vm in lab.inventory():
        name = vm["name"]
        cmd = ("set -e; sudo -n -i id -u; command -v kubectl yq curl wget man vim helm kustomize; "
               "man -w ls; echo fini")
        if name == "base":
            result = lab.guest("base", "bash", "-ec", cmd)
        else:
            result = lab.guest("base", "ssh", "-o", "StrictHostKeyChecking=yes", "-o", "BatchMode=yes",
                               name, cmd)
        require("0" in result.splitlines() and len(result.splitlines()) >= 11, "SSH et outils "+name)
        require(lab.guest(name, "sudo", "-n", "true") == "", "sudo "+name)
        if name.startswith(("cp", "worker")) and lab.profile != "manual":
            shutdown_scopes(lab, name)
    ssh = Terminal([lab.bin, "--profile", lab.profile, "ssh", "base"], lab.env, lab.cwd)
    lab.terms.append(ssh)
    ssh.until(b"$ ", 65)
    ssh.send("test -t 0 && alias k && complete -p k && ssh worker1 'sudo -i id -u' && echo linux-OK\r")
    ssh.until(b"\nlinux-OK", 50)
    ssh.until(b"$ ")
    ssh.close()


def routes(lab):
    def external():
        return lab.k("get", "service", "-n", "traefik", "traefik", "-o", "jsonpath={.status.loadBalancer.ingress[0].ip}")
    eventually(lambda: external().startswith("172.28.255."), 90, "adresse LoadBalancer")
    ip = external()
    lab.k("create", "ingress", "web", "--class=traefik", "--rule=ingress.lab/*=web:80")
    route = {"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
             "metadata": {"name": "web"}, "spec": {"parentRefs": [{"name": "lab", "namespace": "traefik"}],
             "hostnames": ["route.lab"], "rules": [{"backendRefs": [{"name": "web", "port": 80}]}]}}
    lab.k("apply", "-f", "-", data=json.dumps(route))
    for hostname in ["ingress.lab", "route.lab"]:
        def response():
            return "Welcome to nginx" in lab.guest("base", "bash", "-c",
                'curl --max-time 6 -sS -H "Host: $1" "http://$2/" || echo attente', "http", hostname, ip)
        eventually(response, 90, hostname)
    port = lab.k("get", "service", "-n", "traefik", "traefik", "-o", 'jsonpath={.spec.ports[?(@.port==80)].nodePort}')
    require(port.isdigit(), "NodePort absent")
    body = lab.guest("base", "curl", "-fsS", "-H", "Host: ingress.lab", "http://worker1:"+port+"/")
    require("Welcome to nginx" in body, "NodePort")


def drain(lab):
    def running_on(name):
        items = json.loads(lab.k("get", "pods", "-l", "app=migration", "-o", "json"))["items"]
        return [p["metadata"]["uid"] for p in items
                if not p["metadata"].get("deletionTimestamp") and p["spec"].get("nodeName") == name
                and any(c["type"] == "Ready" and c["status"] == "True"
                        for c in p["status"].get("conditions", []))]

    lab.k("cordon", "worker1")
    try:
        lab.k("create", "deployment", "migration", "--image="+NGINX)
        lab.k("rollout", "status", "deployment/migration", "--timeout=110s")
        before = running_on("worker2")
        require(len(before) == 1, "témoin absent sur worker2 avant maintenance")
    finally:
        lab.k("uncordon", "worker1")
    try:
        lab.k("drain", "worker2", "--ignore-daemonsets", "--delete-emptydir-data", "--timeout=110s")
        eventually(lambda: bool(set(running_on("worker1")) - set(before)), 130,
                   "aucun nouveau pod prêt sur worker1 après drainage")
        require(not running_on("worker2"), "ancien pod toujours actif")
        lab.k("rollout", "status", "deployment/web", "--timeout=110s")
        items = json.loads(lab.k("get", "pods", "-l", "app=web", "-o", "json"))["items"]
        require(len(items) == 3 and all(p["spec"]["nodeName"] == "worker1" for p in items), "drain incomplet")
    finally:
        lab.k("uncordon", "worker2")
    lab.k("delete", "deployment", "migration")


def admin(lab):
    require("worker1" in lab.k("top", "nodes"), "mesures nœuds")
    require("web-" in lab.k("top", "pods"), "mesures pods")
    require(lab.k("auth", "can-i", "create", "deployments") == "yes", "RBAC administrateur")
    lab.k("create", "serviceaccount", "readonly")
    lab.k("create", "role", "view-pods", "--verb=get,list", "--resource=pods")
    lab.k("create", "rolebinding", "reader", "--role=view-pods", "--serviceaccount=default:readonly")
    require(lab.k("auth", "can-i", "list", "pods", "--as=system:serviceaccount:default:readonly") == "yes", "RBAC lecture")
    denied = lab.k("auth", "can-i", "delete", "pods", "--as=system:serviceaccount:default:readonly", expected=1)
    require("no" in denied.splitlines(), "RBAC suppression permise")
    for name in ("source", "target", "stream"):
        lab.k("delete", "pod", name)
    drain(lab)
    lab.guest("worker2", "sudo", "systemctl", "stop", "kubelet")
    try:
        lab.k("wait", "--for=condition=Ready=Unknown", "node/worker2", "--timeout=110s")
        require(lab.guest("worker2", "sudo", "journalctl", "-u", "kubelet", "-n", "3"), "journaux absents")
    finally:
        lab.guest("worker2", "sudo", "systemctl", "start", "kubelet")
    lab.k("wait", "--for=condition=Ready", "node/worker2", "--timeout=110s")
    ready(lab)


def wait_control_plane(lab):
    # Le nouveau kubelet peut remplacer les pods statiques après avoir publié sa version.
    # Suivre les conteneurs via le CRI tant que l'API elle-même redémarre.
    components = {"etcd", "kube-apiserver", "kube-scheduler", "kube-controller-manager"}
    previous = {}
    deadline = time.monotonic()+180
    while time.monotonic() < deadline:
        active = json.loads(lab.guest("cp1", "sudo", "crictl", "ps", "-o", "json"))["containers"]
        running = {c["metadata"]["name"]: c["id"] for c in active
                   if c["metadata"]["name"] in components and c["state"] == "CONTAINER_RUNNING"}
        if running.keys() == components and running == previous:
            break
        previous = running
        time.sleep(10 if running.keys() == components else 2)
    else:
        raise TimeoutError("Pods statiques instables sur cp1, actifs "+str(sorted(previous)))
    require(lab.k("get", "--raw=/readyz") == "ok", "API après mise à niveau")
    lab.k("wait", "-n", "kube-system", "--for=condition=Ready", "--timeout=110s",
          *["pod/"+name+"-cp1" for name in sorted(components)])


def extra(lab, t):
    if lab.profile == "manual":
        for node in ("cp1", "worker1", "worker2"):
            lab.guest(node, "sudo", "test", "!", "-e", "/etc/kubernetes/kubelet.conf")
            lab.guest(node, "systemctl", "is-active", "containerd")
            require(lab.guest(node, "kubeadm", "version", "-o", "short") == "v1.37.4", "kubeadm manuel")
        lab.guest("cp1", "sudo", "bash", "/opt/cka/images.sh", "v1.37.4", "cp1", timeout=1000)
        lab.guest("cp1", "sudo", "kubeadm", "init", "--kubernetes-version=v1.37.4",
                  "--pod-network-cidr=10.244.0.0/16", "--apiserver-cert-extra-sans=127.0.0.1",
                  "--skip-token-print", timeout=900)
        lab.cli("config", data="config manual\n")
        require(lab.k("get", "--raw=/readyz") == "ok", "kubeadm manuel")
    elif lab.profile == "ha":
        ready(lab)
        for vm in ("lb1", "cp1"):
            lab.cli("node", "stop", vm, timeout=540)
            time.sleep(12)
            require(lab.k("get", "--raw=/readyz") == "ok", "bascule "+vm)
            lab.k("create", "configmap", "ha-"+vm, "--from-literal=quorum=ok")
        for vm in ("cp1", "lb1"):
            lab.cli("node", "start", vm, timeout=900)
        lab.k("wait", "--for=condition=Ready", "node/cp1", "--timeout=110s")
        ready(lab)
    elif lab.profile == "upgrade":
        ready(lab)
        for n in ("cp1", "worker1", "worker2"):
            print("Mise à niveau de", n, flush=True)
            require(lab.guest(n, "kubeadm", "version", "-o", "short") == "v1.36.8", "départ")
            lab.guest(n, "sudo", "dpkg", "-i", "/opt/cka/upgrade/kubeadm.deb")
            lab.guest(n, "sudo", "bash", "/opt/cka/images.sh", "v1.37.4", n, timeout=1000)
            phase = ["apply", "v1.37.4", "--yes"] if n == "cp1" else ["node"]
            lab.guest(n, "sudo", "kubeadm", "upgrade", *phase, timeout=1500)
            lab.k("drain", n, "--ignore-daemonsets", "--delete-emptydir-data", "--timeout=110s")
            lab.guest(n, "sudo", "bash", "-ec",
                      "cd /opt/cka/upgrade; dpkg -i *.deb; systemctl daemon-reload; systemctl restart kubelet")
            if n == "cp1":
                wait_control_plane(lab)
            eventually(lambda: lab.k("get", "node", n, "-o", "jsonpath={.status.nodeInfo.kubeletVersion}") == "v1.37.4",
                       160, "kubelet "+n)
            lab.k("wait", "--for=condition=Ready", "node/"+n, "--timeout=110s")
            lab.k("uncordon", n)
            print(n, "Ready en v1.37.4", flush=True)
        ready(lab)
    t.close()
