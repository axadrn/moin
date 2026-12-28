package model

import "github.com/axadrn/moin/internal/docsurl"

const (
	Tagline         = "Deploy any app to your Linux VPS. Lose nothing."
	Company         = "Berry Good Ideas LLC"
	Site            = docsurl.Site
	SupportEmail    = "hello@moin.run"
	DescriptionLead = "SSH into your VPS to deploy Docker, Docker Compose, or Railpack apps with Traefik HTTPS, nftables firewall, and encrypted S3 database backups test-restored every day."
	DescriptionSub  = "Works on Hetzner, DigitalOcean, Vultr, Linode, Scaleway, OVHcloud, Netcup, or any Ubuntu/Debian VPS. No server dashboard."
	Description     = DescriptionLead + " " + DescriptionSub
	Repo            = "axadrn/moin"
)
