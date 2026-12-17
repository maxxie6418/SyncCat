#!/usr/bin/env python3
"""Attach the official host updater to one existing SyncCat Compose project."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

PACKAGE = Path(__file__).resolve().parent
MOUNT = "/run/synccat-update"


def require(ok, reason):
    if not ok:
        raise RuntimeError(reason)


def run(*args, env=None):
    result = subprocess.run(args, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    require(result.returncode == 0, "执行失败：" + " ".join(map(str, args[:3])))
    return result.stdout.strip()


def write(path, data, mode=0o600):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as tmp:
        try:
            tmp.write(data)
            tmp.flush()
            if path.exists():
                info = path.stat()
                os.fchown(tmp.fileno(), info.st_uid, info.st_gid)
                mode = info.st_mode & 0o777
            os.fchmod(tmp.fileno(), mode)
            os.replace(tmp.name, path)
        finally:
            if os.path.exists(tmp.name):
                os.unlink(tmp.name)


def set_value(data, key, value):
    pattern = rb"(?m)^[ \t]*(?:export[ \t]+)?" + key.encode() + rb"[ \t]*=.*$"
    line = (key + "=" + value).encode()
    require(len(re.findall(pattern, data)) <= 1, "私有配置存在重复项：" + key)
    if re.search(pattern, data):
        return re.sub(pattern, lambda _: line, data)
    return data + (b"" if data.endswith(b"\n") else b"\n") + line + b"\n"


def verify_mounts(container, config):
    live = {(m["Destination"], m["Type"], m.get("Name") or m["Source"], not m["RW"])
            for m in container["Mounts"] if m["Type"] in ("bind", "volume") and m["Destination"] != MOUNT}
    planned = set()
    for mount in config["services"]["synccat"]["volumes"]:
        kind = mount["type"]
        if kind not in ("bind", "volume") or mount["target"] == MOUNT:
            continue
        src = mount["source"]
        if kind == "volume":
            src = config["volumes"][src]["name"]
        planned.add((mount["target"], kind, src, mount.get("read_only", False)))
    require(live and live == planned, "数据卷或 NAS 挂载与原容器不一致，已停止")


def install(project, version):
    require(os.geteuid() == 0 and Path("/run/systemd/system").is_dir(), "需要 Linux root 和 systemd")
    os.umask(0o077)
    # Compose must resolve from the project's private file, independent of the calling shell.
    clean = {"PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME": "/root"}
    os.environ.clear()
    os.environ.update(clean)
    filters = ["--filter", "label=com.docker.compose.service=synccat"]
    if project:
        filters += ["--filter", "label=com.docker.compose.project=" + project]
    ids = run("docker", "ps", "-q", *filters).split()
    require(len(ids) == 1, "需要唯一运行中的 SyncCat 服务，多项目请指定 --project 项目名")
    cid = ids[0]
    current = json.loads(run("docker", "inspect", cid))[0]
    labels = current["Config"]["Labels"]
    project = labels["com.docker.compose.project"]
    require(re.fullmatch("[a-z0-9][a-z0-9_-]{0,47}", project), "项目名称不支持自动接入")
    files = [Path(p) for p in labels["com.docker.compose.project.config_files"].split(",")]
    root = files[0].parent
    private = root / ".env"
    override = root / "compose.update.yaml"
    require(root.is_absolute() and re.fullmatch(r"/[A-Za-z0-9_./-]+", str(root))
            and str(root) == labels["com.docker.compose.project.working_dir"]
            and labels.get("com.docker.compose.project.environment_file", "") in ("", str(private))
            and files[0].name in ("compose.yaml", "compose.source.yaml")
            and files[1:] in ([], [root / "compose.nas.yaml"], [override], [root / "compose.nas.yaml", override]),
            "仅支持标准项目和同目录 .env，请按部署说明手动接入")
    base = Path("/var/lib/synccat-updater")
    socket = base / project
    unit = Path("/etc/systemd/system") / ("synccat-updater-" + project + ".service")
    binary = base / ("updater-" + project)
    for path in [root, private, *files, override, unit, base, binary, socket]:
        require(not path.is_symlink(), "不支持符号链接：" + str(path))
    for path in [root, private, *files]:
        info = path.stat()
        require(not info.st_mode & 0o002, "部署配置允许任意用户修改，请先检查权限")
    require(private.is_file(), "缺少原项目 .env")
    original = private.read_bytes()
    old = current["Config"]["Image"]
    require(old.startswith("synccat:v") and run("docker", "image", "inspect", "-f", "{{.Id}}", old) == current["Image"],
            "原镜像标签不匹配，无法保证回退")
    command = ["docker", "compose", "-p", project, "--env-file", str(private)]
    flags = []
    for path in files:
        if path != override:
            command += ["-f", str(path)]
            flags += ["--compose", str(path)]
    attached = command + ["-f", str(override)]
    service = f"""[Unit]
Description=SyncCat host updater ({project})
After=docker.service
Requires=docker.service

[Service]
ExecStart={binary} docker-host --project {project} {' '.join(flags)} --env-file {private} --socket-dir {socket}
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
""".encode()

    def probe():
        for _ in range(20):
            try:
                status = run("curl", "-fsS", "--max-time", "2", "--unix-socket", socket / "host.sock", "http://localhost/status")
                if json.loads(status).get("phase"):
                    return
            except RuntimeError:
                pass
            time.sleep(0.5)
        raise RuntimeError("更新器状态检查失败")

    if override in files:
        require(unit.is_file() and unit.read_bytes() == service, "已有其他更新器，请手动核实服务")
        probe()
        print("更新器已接入，无需重复安装")
        return
    require(not any(p.exists() for p in (unit, binary, socket)), "发现已有更新器文件，请先核实服务")
    contents = (PACKAGE / "compose.update.yaml").read_bytes()
    require(not override.exists() or override.read_bytes().replace(b"\r\n", b"\n") == contents.replace(b"\r\n", b"\n"),
            "现有更新挂载文件与发布包不一致")
    updater = (PACKAGE / "synccat-updater").read_bytes()
    run("curl", "--version")
    live_env = dict(item.split("=", 1) for item in current["Config"]["Env"] if "=" in item)
    require(not live_env.get("SYNCCAT_UPDATE_SOCKET"), "已有更新挂载，请先核实服务")
    inherited = {k: live_env[k] for k in ("SYNCCAT_VOLUME_HOST_ROOT", "SYNCCAT_ACTIVATION_CODE") if k in live_env}
    previous = {**clean, **inherited}
    digest = run(*command, "config", "--hash", "synccat", env=previous).split()[-1]
    require(digest == labels["com.docker.compose.config-hash"], "原 Compose 配置与运行容器不一致，请核对 .env 和项目文件")
    before = json.loads(run("docker", "exec", cid, "synccat-server", "ctl", "status"))
    require(before.get("deviceId") and before.get("engineState") == "ready" and old == "synccat:v" + before["appVersion"],
            "无法确认设备、版本或引擎状态")
    target = version or before["appVersion"]
    if version:
        require(re.fullmatch(r"\d+\.\d+\.\d+", version) and
                tuple(map(int, version.split("."))) > tuple(map(int, before["appVersion"].split("-")[0].split("."))),
                "需要更高的正式版本")
        run("docker", "image", "inspect", "synccat:v" + version)
    print("项目", project, old, "→ synccat:v" + target, flush=True)
    data = set_value(original, "SYNCCAT_UPDATE_SOCKET_DIR", str(socket))
    # Keep plain "docker compose up" attached as well as deploy.sh and the service.
    data = set_value(data, "COMPOSE_FILE", ":".join(p.name for p in [*files, override]))
    if version:
        data = set_value(data, "SYNCCAT_VERSION", version)
    volume = inherited.get("SYNCCAT_VOLUME_HOST_ROOT")
    if volume:
        require(re.fullmatch(r"/[a-zA-Z0-9_./-]+", volume), "请手动配置卷路径")
        data = set_value(data, "SYNCCAT_VOLUME_HOST_ROOT", volume)
    up = ["up", "-d", "--no-deps", "--no-build", "--pull", "never", "--wait", "--wait-timeout", "100", "synccat"]
    existed = override.exists()
    started = changed = False
    try:
        if not existed:
            write(override, contents, 0o644)
        write(private, data)
        config = json.loads(run(*attached, "config", "--format", "json"))
        verify_mounts(current, config)
        svc = config["services"]["synccat"]
        require(svc["image"] == "synccat:v" + target and svc["environment"]["SYNCCAT_UPDATE_SOCKET"] == MOUNT + "/host.sock",
                "目标版本或更新器配置不匹配")
        if not base.exists():
            base.mkdir()
            base.chmod(0o755)
        require(base.stat().st_uid == 0 and base.stat().st_mode & 0o022 == 0, "更新器父目录权限不安全")
        write(binary, updater, 0o755)
        write(unit, service, 0o644)
        run("systemctl", "daemon-reload")
        started = True
        run("systemctl", "enable", "--now", unit.name)
        probe()
        require(run("docker", "exec", cid, "synccat-server", "ctl", "update-ready") == "true", "节点同步忙，请空闲后重试")
        changed = True
        run(*attached, *up, env=previous)
        after = json.loads(run(*attached, "exec", "-T", "synccat", "synccat-server", "ctl", "status"))
        require(after.get("deviceId") == before["deviceId"] and after.get("appVersion") == target
                and after.get("engineState") == "ready", "节点身份或健康检查失败")
        run(*attached, "exec", "-T", "synccat", "test", "-S", MOUNT + "/host.sock")
        probe()
        print("接入完成，节点 ID 一致，引擎就绪，容器可访问更新套接字，版本", target)
    except (Exception, KeyboardInterrupt):
        write(private, original)
        if started:
            subprocess.run(["systemctl", "disable", "--now", unit.name], check=False)
        for item in [unit, binary] + ([] if existed else [override]):
            if item.is_file():
                item.unlink()
        run("systemctl", "daemon-reload")
        if socket.is_dir():
            sock = socket / "host.sock"
            if sock.is_socket() and started:
                sock.unlink()
            if not any(socket.iterdir()):
                socket.rmdir()
        if changed:
            run(*command, *up, env=previous)
            print("已恢复原容器配置")
        raise


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--project")
    parser.add_argument("--version", help="已校验并导入本机的正式镜像版本")
    args = parser.parse_args()
    try:
        install(args.project, args.version)
    except (RuntimeError, OSError, ValueError, KeyError) as err:
        sys.exit("接入失败：" + str(err))
