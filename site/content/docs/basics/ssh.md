---
title: "SSH and keys"
nav: "SSH"
description: "SSH is how your computer logs in to your server. Make a key. Give the server its public half. moin server add gives it a name."
group: "Basics"
order: 4
---

SSH is a safe line from your computer to your server. Everything on it is encrypted. moin sends every command over it.

To get in, you need a key. Not a password.

## A key has two halves

```text
your computer                       your server
┌──────────────────┐                ┌──────────────────────────┐
│ id_ed25519       │                │ /root/.ssh/              │
│ private: secret  │ ── proves ──▶  │   authorized_keys        │
│                  │                │   id_ed25519.pub: public │
│ id_ed25519.pub   │                │                          │
└──────────────────┘                └──────────────────────────┘
```

- The **private key** stays on your computer. It is like the key to your front door. Never give it to anyone. Never paste it anywhere.
- The **public key** goes on the server. It is like the lock. Anyone may see it. It only opens for your private key.

When you log in, your computer proves it has the private key. It never sends it.

## Make a key

On your computer:

```bash
ssh-keygen -t ed25519 -C "ada@computer"
```

- `-t ed25519` is the kind of key. Short and strong.
- `-C` is a comment, so you know later whose key it is.

Press Enter to keep the place, `~/.ssh/id_ed25519`. Then it asks for a passphrase. Type one. It locks the key on your disk, so a stolen computer is not a stolen server. Your Mac keychain or `ssh-agent` remembers it, so you don't type it every time.

Load it into the agent once with `ssh-add`. `moin` asks all your servers at once and can't ask for a passphrase, so without the agent it shows each server as unreachable and says to run `ssh-add`.

Two files appear:

```text
~/.ssh/id_ed25519       the private key
~/.ssh/id_ed25519.pub   the public key
```

Show the public one:

```bash
cat ~/.ssh/id_ed25519.pub
```

It is one line that starts with `ssh-ed25519`. Paste that line into your provider's form when you make the server. The provider puts it on the server for you.

## Log in once

```bash
ssh root@203.0.113.7
```

The first time, SSH asks:

```text
The authenticity of host '203.0.113.7' can't be established.
Are you sure you want to continue connecting (yes/no/[fingerprint])?
```

Type `yes`. SSH notes the server's own key in `~/.ssh/known_hosts`. Next time, it checks that it talks to the same server. If that key ever changes, SSH warns you loudly. Stop, and find out why.

`exit` logs you out.

## Give the server a name

Typing the IP each time is tiring. moin gives the server a short name of its own, once, when you add it:

```bash
moin server add root@203.0.113.7
```

moin asks for the name, like `my-server`, and keeps it on the server. From then on every moin command takes the name: `moin app deploy --app my-app --server my-server`. A teammate who adds the same server gets the same name, without typing it.

moin reaches the server the way `ssh root@203.0.113.7` does, with the same keys and the same `~/.ssh/known_hosts`.

Not root? Add it as your user, like `ada@203.0.113.7`. moin then runs `sudo` for you. It needs sudo without a password.

A jump host, another port or another key file? Put them in `~/.ssh/config` on your computer, and add the server by its `Host`:

```text
Host my-box
  HostName 203.0.113.7
  User root
  Port 2222
  IdentityFile ~/.ssh/work_ed25519
```

Then `moin server add my-box`. `my-box` is only how this computer reaches it. The server keeps the name moin asks for.

## More people. More keys.

Each person makes their own key on their own computer. Never share one key.

```bash
moin key --server my-server
moin key add anna.pub --name anna --server my-server
moin key rm anna --server my-server
```

`moin key add` takes Anna's public key, from her `.pub` file, and her name. A private key never leaves a computer: moin refuses one. [The team](/docs/security#the-team)

## If it goes wrong

- **`Permission denied (publickey)`.** The server does not know this key. Check that the `.pub` line is on the server, and that `IdentityFile` names the right file.
- **Lost your computer.** Take its key out from another computer: `moin key rm ada --server my-server`. Or in your provider's web console.
- **The private key leaked.** Same: take it out now, and make a new one.
