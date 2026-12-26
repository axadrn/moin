package model

import (
	"fmt"

	"github.com/axadrn/moin/internal/build"
)

type Mark string

const (
	MarkYes     Mark = "yes"
	MarkPart    Mark = "part"
	MarkNo      Mark = "no"
	MarkUnknown Mark = "unknown"
	MarkNone    Mark = ""
)

func (m Mark) Counted() bool {
	return m == MarkYes || m == MarkPart || m == MarkNo
}

type CompareCell struct {
	Mark   Mark
	Short  string
	Detail string
	Source string
}

func yes(short, detail, source string) CompareCell {
	return CompareCell{MarkYes, short, detail, source}
}

func part(short, detail, source string) CompareCell {
	return CompareCell{MarkPart, short, detail, source}
}

func no(short, detail, source string) CompareCell {
	return CompareCell{MarkNo, short, detail, source}
}

func plain(short, detail, source string) CompareCell {
	return CompareCell{MarkNone, short, detail, source}
}

func notDocumented(source string) CompareCell {
	return CompareCell{MarkUnknown, "Not documented", "", source}
}

type CompareRow struct {
	Group string
	Label string
	Ours  CompareCell
}

type Competitor struct {
	Slug  string
	Name  string
	Read  string
	Lead  string
	Line  string
	Cells []CompareCell
}

var CompareGroups = []string{"Security", "Your data", "Every day"}

var CompareRows = []CompareRow{
	{"Security", "Only you can command your server", yes("You, over SSH", "Your key, over SSH. "+build.Name+" cloud cannot.", "/docs/security#who-can-command-your-server")},
	{"Security", "Can close every public TCP port", yes("One command + tunnel", "SSH starts open. "+build.Name+" server secure closes public SSH with Tailscale, and a Cloudflare Tunnel closes 80 and 443.", "/docs/security#no-open-ports")},
	{"Security", "The web proxy can't control Docker", yes("No Docker access", "The proxy reads route files read-only. It never touches the Docker socket.", "/docs/security#the-proxy")},
	{"Security", "A break-in stays on one server", yes("That one server", "No dashboard. "+build.Name+" gives no server a key to another server.", "/docs/security#if-a-server-is-hacked")},
	{"Security", "Where your secrets live", plain("On your server, root only", "One root-only file per app. Sent straight over your SSH connection.", "/docs/security#where-your-secrets-live")},
	{"Security", "Backups encrypted", yes("Always (post-quantum age)", "Locked on your server before upload. Even future quantum computers should not open it.", "/docs/backups#encryption")},
	{"Security", "Signed releases, checked", yes("Yes", "Your computer checks the Ed25519 signature and SHA-256. Your server checks the SHA-256 again.", "/docs/security#updates")},
	{"Security", "Security advisories, last two years", plain("None", "None published.", "https://github.com/"+Repo+"/security/advisories")},
	{"Your data", "Database backups", yes("6 databases + optional app files", "SQLite, Postgres, MySQL, MariaDB, MongoDB, and ClickHouse found automatically, plus optional app files and volumes.", "/docs/backups#what-moin-backs-up")},
	{"Your data", "Restored and checked every day", yes("Every day", "Boots a fresh database, restores the newest backup, and reads it to prove it works.", "/docs/backups")},
	{"Your data", "A backup a hacked server can't delete", plain(fmt.Sprintf("Locked bucket, or %d GB in %s cloud", CloudBackupGB, build.Name), fmt.Sprintf("Lock your own bucket and %s checks the lock. Or %s cloud keeps %d GB of database backups locked for %d days so even root cannot erase them.", build.Name, build.Name, CloudBackupGB, CloudLockDays), "/docs/backups#lock-your-bucket")},
	{"Every day", "Zero-downtime deploys", yes("Built in, with health checks", "Boots the new container, checks health before switching traffic, and leaves the old app untouched if it fails. Some changes, like shared networks or several services, restart briefly.", "/docs/deploy#deploys-without-downtime")},
	{"Every day", "Branch preview deploys", yes("Built in, auto-cleaned", "Turn it on once. Up to 10 branches get their own HTTPS link. Delete the branch and "+build.Name+" removes the preview.", "/docs/deploy#preview-deploys")},
	{"Every day", "Create a server from the CLI", yes("6 providers, token stays local", "Run "+build.Name+" server create on Hetzner, DigitalOcean, Vultr, Linode, Scaleway, or UpCloud. Your API token stays on your laptop.", "/docs/cli#server")},
	{"Every day", "Notices when a server is gone", yes(build.Name+" cloud (1-min checks, 90d)", "1-minute external checks, 90-day uptime history, and alerts within minutes when a server goes quiet.", "/docs/cloud")},
	{"Every day", "Public status pages", yes(build.Name+" cloud", "Fast plain-HTML status pages at status."+build.Name+".run/<slug> with 90-day uptime and incidents.", "/docs/cloud#public-status-pages")},
	{"Every day", "Cron job alerts", yes(build.Name+" cloud", "Messages you when a job is late, using a secret ping URL.", "/docs/cloud#cron-heartbeats")},
	{"Every day", "What you write", yes("Nothing, or a compose file", "No Dockerfile needed. "+build.Name+" figures out how to build your app.", "/docs/deploy")},
	{"Every day", "Where it builds", yes("On your server", "Code goes over SSH. No Docker on your laptop, no image registry.", "/docs/deploy")},
	{"Every day", "Several servers, no downtime", plain("One server per app", build.Name+" is built for one server. For many servers, look at uncloud or Kamal.", "")},
	{"Every day", "Open source", yes("100% Apache-2.0", "All "+build.Name+" code is Apache-2.0. No paid-only code.", "https://github.com/"+Repo+"/blob/main/LICENSE")},
}

var Competitors = []Competitor{
	{
		Slug: "coolify",
		Name: "Coolify",
		Read: "Nov 28, 2026",
		Lead: "Coolify is a web dashboard that logs in to your servers with a key it keeps. " + build.Name + " has no dashboard: only your SSH key can command your server.",
		Line: "A web dashboard that keeps an SSH key to every server it manages.",
		Cells: []CompareCell{
			no("Whoever runs Coolify", "It logs in over SSH with your private key, as root or a sudo user. Coolify Cloud gets that key from you.", "https://coolify.io/docs/start-with-cloud"),
			no("8000, 6001, 6002 and SSH", "Its dashboard, live updates and terminal answer on 8000, 6001 and 6002 until you close them. Port 22 for SSH, 80 and 443 for apps.", "https://coolify.io/docs/knowledge-base/server/firewall"),
			no("It has the Docker socket", "Its proxy mounts the Docker socket read-only. That does not limit the Docker API.", "https://github.com/coollabsio/coolify/blob/f55221789d0f39a1157de2e4728b5538cb916d33/bootstrap/helpers/proxy.php#L790"),
			no("Every server it manages", "Coolify stores the SSH private keys it uses to connect to your servers.", "https://coolify.io/docs/core/security/credentials/ssh-keys"),
			plain("In its database, encrypted", "Encrypted with APP_KEY, which sits in /data/coolify/source/.env on the same server.", "https://coolify.io/docs/get-started/installation"),
			notDocumented("https://coolify.io/docs/databases/backups"),
			no("Not checked", "Its install script checks no checksum or signature.", "https://cdn.coollabs.io/coolify/install.sh"),
			plain("70", "21 critical, 26 high, 15 medium, 8 low. Published January 2025 to July 2026.", "https://github.com/coollabsio/coolify/security/advisories"),
			yes("Six engines, on a schedule", "PostgreSQL, MySQL, MariaDB, MongoDB, ClickHouse and SQLite. On the server, and in S3 if you add it.", "https://coolify.io/docs/databases/backups"),
			no("By hand", "Its docs: a successful backup only proves that Coolify created a file. Restore one yourself to check it.", "https://coolify.io/docs/databases/backups"),
			plain("Its key can delete", "Coolify removes old backups from S3 by your retention, and deletes a backup from every S3 storage.", "https://coolify.io/docs/databases/backups"),
			part("Not for Compose", "Its docs say rolling updates do not guarantee zero downtime and do not apply to Compose apps.", "https://coolify.io/docs/applications/deployments/rolling-updates"),
			yes("Pull request previews", "Deploys preview URLs for pull requests via GitHub, GitLab, Bitbucket, or Gitea webhooks.", "https://coolify.io/docs/knowledge-base/git/github/integration"),
			part("Hetzner via dashboard", "Supports Hetzner Cloud server creation from its web dashboard using an API token stored in Coolify.", "https://coolify.io/docs/knowledge-base/server/introduction"),
			yes("Yes", "It alerts when it cannot reach a server after two checks.", "https://coolify.io/docs/core/notifications/events"),
			no("No", "Coolify has no built-in public status page.", "https://coolify.io/docs/core/notifications/events"),
			no("No", "Runs scheduled tasks inside containers, with no external ping URL.", "https://coolify.io/docs/knowledge-base/server/automated-cleanup"),
			part("Settings in its dashboard", "A Git repository, a Dockerfile or an image, set up in the dashboard.", "https://coolify.io/docs/applications/"),
			yes("On your server", "By default on the server it deploys to. A build server is optional.", "https://coolify.io/docs/core/infrastructure/servers/build-servers"),
			plain("Several servers. Rolling updates, not for compose", "Its docs say rolling updates do not guarantee zero downtime.", "https://coolify.io/docs/applications/deployments/rolling-updates"),
			yes("Yes", "Apache-2.0.", "https://github.com/coollabsio/coolify"),
		},
	},
	{
		Slug: "dokploy",
		Name: "Dokploy",
		Read: "Dec 2, 2026",
		Lead: "Dokploy is a web dashboard that logs in to your servers over SSH. " + build.Name + " has no dashboard: only your SSH key can command your server.",
		Line: "A web dashboard that connects to your servers with an SSH key.",
		Cells: []CompareCell{
			no("Whoever runs Dokploy", "It connects over SSH with a key, often as root. Dokploy Cloud logs in from its own servers.", "https://docs.dokploy.com/docs/core/cloud"),
			no("3000 and SSH", "Its web interface answers on port 3000 until you turn that off. 80 and 443 for apps.", "https://docs.dokploy.com/docs/core/installation"),
			no("It has the Docker socket", "Its proxy mounts the Docker socket. Read-write when Dokploy re-creates the proxy.", "https://github.com/Dokploy/dokploy/blob/8723e555e2dbdf6c6bf49d6553ce2599f1faa6ed/packages/server/src/setup/traefik-setup.ts#L118"),
			no("Every remote server", "Dokploy keeps the SSH keys to your remote servers. New keys are encrypted since v0.31.5. Older keys stay in plain text until you make them again.", "https://docs.dokploy.com/docs/core/ssh-keys"),
			notDocumented("https://docs.dokploy.com/docs/core/variables"),
			notDocumented("https://docs.dokploy.com/docs/core/databases/backups"),
			no("Not checked", "Its install script checks no checksum or signature.", "https://dokploy.com/install.sh"),
			plain("135", "64 critical, 45 high, 24 medium, 2 low. Published July 2025 to November 2026. Dokploy says it fixed 160.", "https://github.com/Dokploy/dokploy/security/advisories"),
			yes("Five engines, on a schedule", "PostgreSQL, MySQL, MariaDB, MongoDB and libSQL, to S3.", "https://docs.dokploy.com/docs/core/databases/backups"),
			no("By hand", "Its docs say to run a backup and check the bucket for the result.", "https://docs.dokploy.com/docs/core/databases/backups"),
			plain("Its key can delete", "Keep the latest N backups removes older ones from the bucket.", "https://docs.dokploy.com/docs/core/databases/backups"),
			part("Swarm settings needed", "Requires configuring Docker Swarm health checks and start-first update order in cluster settings.", "https://docs.dokploy.com/docs/core/applications/zero-downtime"),
			yes("Pull request previews", "Creates preview deployments for GitHub, GitLab, Bitbucket, and Gitea pull requests.", "https://docs.dokploy.com/docs/core/applications/preview-deployments"),
			no("Bring your own server", "Connects to existing servers over SSH; does not create cloud servers.", "https://docs.dokploy.com/docs/core/remote-servers/instructions"),
			part("Deploys, backups and load", "Its alerts list builds, deploys, backups, cleanup, restarts and CPU or memory thresholds.", "https://docs.dokploy.com/docs/core/overview"),
			no("No", "Dokploy has no built-in public status page.", "https://docs.dokploy.com/docs/core/overview"),
			no("No", "Schedules jobs on your server, with no external ping URL.", "https://docs.dokploy.com/docs/core/overview"),
			part("Settings in its dashboard", "GitHub, GitLab, Bitbucket, Gitea, Git, Docker, or a zip you upload.", "https://docs.dokploy.com/docs/core/providers"),
			notDocumented("https://docs.dokploy.com/docs/core/remote-servers/instructions"),
			plain("Several servers", "Remote servers over SSH.", "https://docs.dokploy.com/docs/core/remote-servers/instructions"),
			part("Partial Apache-2.0", "Apache-2.0, except the code in its proprietary folder.", "https://github.com/Dokploy/dokploy/blob/canary/LICENSE.MD"),
		},
	},
	{
		Slug: "kamal",
		Name: "Kamal",
		Read: "Nov 28, 2026",
		Lead: "Both deploy over SSH with your key. Kamal builds on your laptop and deploys to many servers. " + build.Name + " builds on your server and tests your backups every day.",
		Line: "Builds on your laptop and deploys to many servers.",
		Cells: []CompareCell{
			yes("Who has SSH", "Servers need nothing but your SSH key.", "https://kamal-deploy.org/"),
			no("SSH", "Port 22 by default.", "https://kamal-deploy.org/docs/configuration/ssh/"),
			yes("No Docker access", "kamal-proxy gets only its own config folders.", "https://github.com/basecamp/kamal/blob/bdefb8945ad61751b36d53f789df8c69cf3d0fbb/lib/kamal/commands/proxy.rb#L10-L24"),
			yes("That one server", "There is no dashboard. The SSH key stays on your laptop.", "https://kamal-deploy.org/"),
			plain("Your laptop, then the server", "Read from .kamal/secrets on your laptop, then kept in an env file on the server.", "https://kamal-deploy.org/docs/configuration/environment-variables/"),
			plain("No backups", "Nothing to encrypt.", "https://kamal-deploy.org/docs/configuration/accessories/"),
			notDocumented("https://kamal-deploy.org/docs/installation/"),
			plain("None, 2 for its proxy", "None for Kamal. kamal-proxy has one high and one medium, from October 2026.", "https://github.com/basecamp/kamal-proxy/security/advisories"),
			no("Not built in", "Its docs on accessories, where a database runs, do not mention backups.", "https://kamal-deploy.org/docs/configuration/accessories/"),
			no("No backups", "Nothing to restore.", "https://kamal-deploy.org/docs/configuration/accessories/"),
			plain("No backups", "Nothing to keep.", "https://kamal-deploy.org/docs/configuration/accessories/"),
			yes("Built in", "kamal-proxy checks readiness before switching traffic to the new container.", "https://kamal-deploy.org/docs/configuration/proxy/"),
			no("No", "Kamal deploys configured destinations with no automatic branch previews.", "https://kamal-deploy.org/"),
			no("Bring your own server", "Deploys to existing servers listed in deploy.yml.", "https://kamal-deploy.org/docs/configuration/servers/"),
			notDocumented("https://kamal-deploy.org/docs/configuration/proxy/"),
			no("No", "Kamal is a deploy tool with no status pages.", "https://kamal-deploy.org/"),
			no("No", "Not built in.", "https://kamal-deploy.org/"),
			no("deploy.yml and a Dockerfile", "kamal init makes config/deploy.yml. The Dockerfile sits at the top of your project.", "https://kamal-deploy.org/docs/installation/"),
			part("Your laptop, then a registry", "With localhost as the registry server, Kamal runs a local registry.", "https://kamal-deploy.org/docs/configuration/docker-registry/"),
			plain("Yes", "A list of servers, zero-downtime deploys.", "https://kamal-deploy.org/"),
			yes("Yes", "MIT.", "https://github.com/basecamp/kamal"),
		},
	},
	{
		Slug: "uncloud",
		Name: "uncloud",
		Read: "Nov 28, 2026",
		Lead: "Both run over SSH with no central server. uncloud spreads apps across machines without downtime. " + build.Name + " focuses on one server and tests your backups every day.",
		Line: "Runs Compose across machines without downtime.",
		Cells: []CompareCell{
			yes("Who has SSH", "uc connects to your machines over SSH. No central server.", "https://uncloud.run/"),
			no("SSH and WireGuard", "uc connects over SSH. Machines talk over WireGuard on UDP port 51820.", "https://uncloud.run/docs/cli-reference/uc_machine_init"),
			yes("No Docker socket", "Its Caddy proxy mounts no Docker socket.", "https://github.com/psviderski/uncloud/blob/d1d496cf3274e186acfb9e11adfe7f87a8b52f9c/pkg/client/caddy.go#L166-L170"),
			no("Every machine", "No central server: every machine holds the full cluster state and can command every other machine.", "https://github.com/psviderski/uncloud"),
			plain("Your laptop, at each deploy", "Read from your password manager or a file when you deploy, then set on the container.", "https://uncloud.run/docs/concepts/secrets"),
			plain("No backups", "Nothing to encrypt.", "https://uncloud.run/docs/"),
			part("A checksum", "Its install script checks a SHA-256 sum from the same release. No signature.", "https://get.uncloud.run/install.sh"),
			plain("None", "None published.", "https://github.com/psviderski/uncloud/security/advisories"),
			no("Not built in", "Its docs list no backups.", "https://uncloud.run/docs/"),
			no("No backups", "Nothing to restore.", "https://uncloud.run/docs/"),
			plain("No backups", "Nothing to keep.", "https://uncloud.run/docs/"),
			yes("Built in", "Rolling deploys start and check the new container before stopping the old one.", "https://uncloud.run/docs/guides/deployments/rolling-deployments"),
			no("No", "Not built in.", "https://uncloud.run/docs/"),
			no("Bring your own server", "Initializes existing machines over SSH.", "https://uncloud.run/docs/cli-reference/uc_machine_init"),
			no("Coming", "Alerts are marked coming soon in Uncloud's paid cloud.", "https://uncloud.run/"),
			no("No", "Not built in.", "https://uncloud.run/"),
			no("No", "Not built in.", "https://uncloud.run/"),
			yes("A compose file", "Standard Compose, no new spec.", "https://uncloud.run/"),
			part("Your laptop", "Built with your local Docker, then pushed straight to the machines. No registry.", "https://uncloud.run/docs/guides/deployments/deploy-app"),
			plain("Yes", "A cluster of machines. Rolling deploys start the new container first, so there is no downtime.", "https://uncloud.run/docs/guides/deployments/rolling-deployments"),
			yes("Yes", "Apache-2.0.", "https://github.com/psviderski/uncloud"),
		},
	},
	{
		Slug: "dokku",
		Name: "Dokku",
		Read: "Nov 28, 2026",
		Lead: "Both run on your server over SSH with your key. Dokku leaves backup testing to you. " + build.Name + " restores and checks a backup every day.",
		Line: "Runs on your server. Testing backups is up to you.",
		Cells: []CompareCell{
			yes("Who has SSH", "You add your public key to the server. Commands and pushes log in with it.", "https://dokku.com/docs/deployment/user-management/"),
			no("SSH", "Remote commands and git remotes use SSH. The official client uses port 22 by default.", "https://dokku.com/docs/deployment/remote-commands/"),
			part("Not by default", "Its default proxy, nginx, has no Docker access. Its optional Traefik and Caddy proxies get the Docker socket.", "https://github.com/dokku/dokku/blob/fe93f24a8aa1535c32c4e8f6f3ceb1bea55ff7f7/plugins/proxy/triggers.go#L59"),
			yes("That one server", "There is no dashboard. You push with your own SSH key.", "https://dokku.com/docs/deployment/user-management/"),
			plain("On the server", "Set per app with dokku config:set.", "https://dokku.com/docs/configuration/environment-variables/"),
			part("Once you turn it on", "The Postgres plugin encrypts backups with a passphrase or a GPG key you set.", "https://github.com/dokku/dokku-postgres"),
			yes("Signed packages", "Installed and updated with apt, from its repository with its GPG key.", "https://dokku.com/docs/getting-started/install/debian/"),
			plain("6", "5 critical, 1 medium. Published May to September 2026.", "https://github.com/dokku/dokku/security/advisories"),
			yes("Postgres, on a schedule", "With the official Postgres plugin. To S3 or an S3-compatible bucket.", "https://github.com/dokku/dokku-postgres"),
			no("By hand", "Its docs say to test your backups regularly yourself.", "https://dokku.com/docs/advanced-usage/backup-recovery/"),
			notDocumented("https://github.com/dokku/dokku-postgres"),
			yes("Built in", "Runs zero-downtime checks before shifting nginx traffic to new containers.", "https://dokku.com/docs/deployment/zero-downtime-deploys/"),
			no("No", "Not built in. Requires external CI scripts to create and destroy apps.", "https://dokku.com/docs/"),
			no("Bring your own server", "Installs on an existing Linux server you provision yourself.", "https://dokku.com/docs/getting-started/installation/"),
			notDocumented("https://dokku.com/docs/deployment/zero-downtime-deploys/"),
			no("No", "Not built in.", "https://dokku.com/docs/"),
			no("No", "Not built in.", "https://dokku.com/docs/"),
			yes("Nothing, or a Dockerfile", "git push with buildpacks, a Dockerfile or an image.", "https://dokku.com/docs/deployment/methods/git/"),
			yes("On your server", "git push sends the source. The server builds it.", "https://dokku.com/docs/deployment/methods/git/"),
			plain("One server, more with k3s", "Several servers with its k3s scheduler.", "https://dokku.com/docs/deployment/schedulers/k3s/"),
			yes("Yes", "MIT.", "https://github.com/dokku/dokku"),
		},
	},
}

type Score struct {
	Facts, Wins, Ours, Theirs int
}

func (c Competitor) Score() Score {
	var score Score
	for i, cell := range c.Cells {
		if !cell.Mark.Counted() {
			continue
		}
		ours := CompareRows[i].Ours.Mark
		if !ours.Counted() {
			continue
		}
		score.Facts++
		if ours == MarkYes {
			score.Ours++
		}
		if cell.Mark == MarkYes {
			score.Theirs++
		}
		if ours == MarkYes && cell.Mark != MarkYes {
			score.Wins++
		}
	}
	return score
}

func (c Competitor) ScoreLine() string {
	score := c.Score()
	return fmt.Sprintf("%s wins %d of %d", build.Name, score.Wins, score.Facts)
}

func FindCompetitor(slug string) (Competitor, bool) {
	for _, competitor := range Competitors {
		if competitor.Slug == slug {
			return competitor, true
		}
	}
	return Competitor{}, false
}
