---
title: "Linux and the terminal"
nav: "Linux & terminal"
description: "Your server has no screen. You talk to it by typing. The ten Linux commands you need to look around. What each one shows."
group: "Basics"
order: 3
---

Your server runs Linux with no screen or mouse. You type commands in a terminal and it answers in text. moin handles the hard work; these ten commands let you look around.

## Log in

From your computer:

```bash
ssh root@203.0.113.7
```

Your prompt switches to the server's name. Every command runs there until you type `exit`. [SSH and keys](/docs/basics/ssh)

## Ten commands

**1. `ls`** lists files in a folder (`-la` includes hidden files, owners, and sizes):

```bash
ls
ls -la /etc/moin
```

**2. `cd`** changes folders (`..` goes up one level, `cd` alone goes home):

```bash
cd /var/lib/moin
cd ..
cd
```

**3. `cat`** prints a file:

```bash
cat /etc/os-release
```

**4. `nano`** edits a file (Ctrl+O then Enter saves, Ctrl+X quits):

```bash
nano notes.txt
```

**5. `sudo`** runs one command as root (not needed if you are already root):

```bash
sudo cat /etc/moin/config.yml
```

**6. `systemctl`** checks and restarts background services (`q` exits status):

```bash
systemctl status moin-daemon
sudo systemctl restart moin-daemon
```

**7. `journalctl`** reads service logs (`-n 50` for the last 50 lines, `-f` to follow until Ctrl+C):

```bash
journalctl -u moin-daemon -n 50
journalctl -u moin-daemon -f
```

**8. `df`** shows disk space (`-h` for readable sizes; check `/`, moin alerts at 90%):

```bash
df -h
```

**9. `free`** shows memory (`available` is what is left for new builds and apps):

```bash
free -h
```

**10. `docker ps`** lists running containers (use `sudo docker ps` if not root). [Docker and compose](/docs/basics/docker)

```bash
docker ps
```

## Helpful keys

- **Tab:** finishes file and command names.
- **Up arrow:** recalls your last command.
- **Ctrl+C:** stops the running command.
- **Ctrl+L:** clears the screen.

## With moin

You rarely need to SSH in yourself. Run these from your computer instead:

```bash
moin app logs --app my-app --server my-server
moin app exec --app my-app --server my-server -- sh
```

`moin app logs --follow` streams live app output; `moin app exec` opens a shell inside the container. [Deploy](/docs/deploy#logs)
