"""Starts the live host's containers on this machine, as Terraform describes them.

Called by scripts/live-rebuild-check.sh. It reads the task definitions out of
`terraform test -json -verbose`, so images, commands, environment, users, memory
limits and mounts are the ones the host would get, not a copy typed here.

What differs from the host: throwaway secrets, our image built locally, the
host's directories under a temporary one, one bridge network namespace with the
site's port published on 127.0.0.1, and the site told it is not behind
CloudFront. The daily backup task is not started: it uploads to S3.
"""

import base64
import json
import os
import secrets
import subprocess
import sys
import time

# The order they are started in. ECS starts them all at once and restarts what
# exits too early; --restart on-failure does the same here.
ORDER = ["postgres", "kafka", "site", "tracker", "prometheus", "grafana", "alertmanager", "node-exporter"]
HOLDER_IMAGE_TASK = "postgres"  # its image is at hand and has `sleep`
WAIT_SECONDS = 420  # Grafana's first start takes minutes on a busy machine


def definitions(plan_path):
    """family without "zz-live-" -> (containers, {volume name: host path})."""
    tasks = {}
    with open(plan_path, encoding="utf-8") as lines:
        for line in lines:
            message = json.loads(line)
            if message["type"] != "test_plan":
                continue
            for change in message["test_plan"]["resource_changes"]:
                after = change["change"]["after"]
                if change["type"] != "aws_ecs_task_definition" or not after["family"].startswith("zz-live-"):
                    continue
                volumes = {v["name"]: v.get("host_path") for v in after.get("volume") or []}
                tasks[after["family"][len("zz-live-"):]] = (json.loads(after["container_definitions"]), volumes)
    missing = [name for name in ORDER if name not in tasks]
    if missing:
        sys.exit(f"the Terraform plan has no task definition for: {', '.join(missing)}")
    return tasks


def docker(*args, env=None, check=True):
    done = subprocess.run(["docker", *args], env=env, capture_output=True, text=True)
    if check and done.returncode != 0:
        sys.exit(f"docker {args[0]} failed: {done.stderr.strip()}")
    return done


class Host:
    def __init__(self, prefix, work, image, port):
        self.prefix, self.work, self.image, self.port = prefix, work, image, port
        self.started = []
        self.secrets = {
            "ZZ_POSTGRES_PASSWORD": secrets.token_hex(32),
            "ZZ_TOKEN_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
            "ZZ_PLAYER_SALT": secrets.token_hex(16),
            "ZZ_CONTACT_EMAIL": "rebuild-check@example.com",
        }

    def name(self, container):
        return f"{self.prefix}-{container}"

    def hold(self, image):
        name = self.name("net")
        self.started.append(name)
        docker("run", "-d", "--name", name, "-p", f"127.0.0.1:{self.port}:8080",
               "--entrypoint", "sleep", image, "infinity")

    def start(self, container, volumes):
        name = self.name(container["name"])
        environment = {e["name"]: e["value"] for e in container.get("environment", [])}
        if container["name"] == "site":
            environment["ZZ_LISTEN"] = "0.0.0.0:8080"  # the published port must reach it
            environment["ZZ_BASE_URL"] = f"http://localhost:{self.port}"
            environment["ZZ_BEHIND_CLOUDFRONT"] = "false"
        for secret in container.get("secrets", []):
            environment[secret["name"]] = self.secrets[secret["valueFrom"].rsplit("/", 1)[1]]

        args = ["--name", name, "--network", f"container:{self.name('net')}",
                "--memory", f"{container['memory']}m", "--memory-reservation", f"{container['memoryReservation']}m"]
        # Values go through this process's environment, not the command line.
        for key in environment:
            args += ["-e", key]
        if "user" in container:
            args += ["--user", container["user"]]
        for mount in container.get("mountPoints", []):
            path = volumes[mount["sourceVolume"]]
            mode = "ro" if mount.get("readOnly") else "rw"
            args += ["-v", f"{self.work}/host{path}:{mount['containerPath']}:{mode}"]
        entry = container.get("entryPoint", [])
        if entry:
            args += ["--entrypoint", entry[0]]
        image = container["image"]
        if ".dkr.ecr." in image:
            image = self.image
        command = [*entry[1:], *container.get("command", [])]
        self.started.append(name)
        env = {**os.environ, **environment}
        if container["essential"]:
            docker("run", "-d", "--restart", "on-failure", *args, image, *command, env=env)
        else:
            docker("run", *args, image, *command, env=env)  # must end well before its neighbour starts

    def probe(self, url):
        """GET from inside the namespace, with the wget of the Prometheus image."""
        done = docker("exec", self.name("prometheus"), "wget", "-qO-", url, check=False)
        return done.stdout if done.returncode == 0 else None

    def targets_up(self):
        body = self.probe("http://127.0.0.1:9090/api/v1/targets")
        if body is None:
            return False
        health = {t["labels"]["job"]: t["health"] for t in json.loads(body)["data"]["activeTargets"]}
        return all(health.get(job) == "up" for job in ("tracker", "site", "node"))

    def state(self, name):
        out = docker("inspect", "-f", "{{.State.Running}} {{.RestartCount}}", name, check=False).stdout.split()
        return (False, -1) if len(out) != 2 else (out[0] == "true", int(out[1]))

    def wait(self, what, ready):
        deadline = time.monotonic() + WAIT_SECONDS
        while not ready():
            if time.monotonic() > deadline:
                self.logs()
                sys.exit(f"FAIL  {what}: not within {WAIT_SECONDS} s")
            time.sleep(3)
        print(f"PASS  {what}", flush=True)

    def logs(self):
        for name in self.started[1:]:
            done = docker("logs", "--tail", "15", name, check=False)
            print(f"---- {name} {self.state(name)}\n{done.stdout}{done.stderr}", file=sys.stderr)

    def remove(self):
        for name in reversed(self.started):
            docker("rm", "-f", "-v", name, check=False)


def main():
    plan_path, work, image, port, prefix = sys.argv[1:6]
    tasks = definitions(plan_path)
    host = Host(prefix, work, image, port)
    check = sys.argv[6:]  # the command that looks at the running site
    try:
        host.hold(tasks[HOLDER_IMAGE_TASK][0][0]["image"])
        essential = []
        for task in ORDER:
            containers, volumes = tasks[task]
            for container in containers:
                host.start(container, volumes)
                if container["essential"]:
                    essential.append(host.name(container["name"]))
        host.wait("Prometheus reaches the tracker, the site and node_exporter", host.targets_up)
        host.wait("Grafana answers", lambda: host.probe("http://127.0.0.1:3000/api/health") is not None)
        host.wait("Alertmanager is ready", lambda: host.probe("http://127.0.0.1:9095/-/ready") is not None)
        before = {name: host.state(name) for name in essential}
        time.sleep(20)
        unsteady = [n for n in essential if not host.state(n)[0] or host.state(n) != before[n]]
        if unsteady:
            host.logs()
            sys.exit(f"FAIL  not running steadily: {', '.join(unsteady)}")
        print(f"PASS  all {len(essential)} containers keep running", flush=True)
        if subprocess.run(check).returncode != 0:
            host.logs()
            sys.exit("FAIL  live-check")
    finally:
        # The containers made files as other users; a container removes them.
        postgres_image = tasks[HOLDER_IMAGE_TASK][0][0]["image"]
        host.remove()
        docker("run", "--rm", "--network", "none", "-v", f"{work}:/work", "--entrypoint", "rm",
               postgres_image, "-rf", "/work/host", check=False)


if __name__ == "__main__":
    main()
