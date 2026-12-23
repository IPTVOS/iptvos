package geoip

import "regexp"

// The built-in list of data-centre networks: hosters, clouds and VPN
// providers by network number and by the name the ASN database gives them.
// Used where a person's address is told from a machine's (the VPN block of
// the lines, the visitor statistics' data-centre flag).

// HostingASN reports whether a network number is on the list.
func HostingASN(asn int64) bool { return hostingASNs[asn] }

// HosterName reports whether an organisation's name is a hoster's, a
// cloud's or a VPN network's.
func HosterName(org string) bool { return org != "" && hosterName.MatchString(org) }

// HostingNetwork reports whether a network (its number and name as
// Service.ASN gives them) is a data-centre network.
func HostingNetwork(asn int64, org string) bool { return hostingASNs[asn] || HosterName(org) }

// hosterName matches organisation names of hosters, clouds and VPN networks.
var hosterName = regexp.MustCompile(`(?i)\b(hosting|hoster|datacenter|data[ -]?centre|data[ -]?center|vps|vpn|proxy|colocation|colo|dedicated|cloud (services|computing|infrastructure)|digitalocean|linode|akamai connected cloud|vultr|choopa|ovh|hetzner|contabo|leaseweb|m247|amazon (technologies|data services|\.com)|aws|google cloud|microsoft azure|oracle cloud|alibaba|tencent cloud|scaleway|ionos|g-?core|datacamp|cdn77|zenlayer|psychz|quadranet|hostwinds|hostinger|worldstream|serverius|nforce|i3d|frantech|buyvm|ramnode|kamatera|upcloud|interserver|colocrossing|hivelocity|equinix|limestone|sharktech|clouvider|xtom|aeza|stark industries|pq hosting|servers\.com|packethub|tzulo|path network|ipxo|cyberghost|nordvpn|expressvpn|surfshark|mullvad|private internet access|protonvpn|hide\.me|windscribe)\b`)

// hostingASNs are networks of hosters, clouds and VPN providers.
var hostingASNs = map[int64]bool{
	16509: true, 14618: true, 8987: true, // Amazon AWS
	15169: true, 396982: true, 19527: true, // Google Cloud
	8075: true, 8068: true, // Microsoft Azure
	31898: true,               // Oracle Cloud
	14061: true,               // DigitalOcean
	63949: true,               // Linode / Akamai
	20473: true,               // Vultr / Choopa
	16276: true,               // OVH
	24940: true, 213230: true, // Hetzner
	51167: true, 40021: true, // Contabo
	60781: true, 28753: true, 16265: true, 59253: true, // Leaseweb
	9009:  true,               // M247 (many VPNs)
	60068: true, 212238: true, // Datacamp / CDN77 (many VPNs)
	12876:  true,               // Scaleway
	8560:   true,               // IONOS
	199524: true, 202422: true, // G-Core
	21859: true,              // Zenlayer
	36352: true,              // ColoCrossing
	53667: true,              // FranTech / BuyVM
	62567: true,              // DigitalOcean (older)
	45102: true, 37963: true, // Alibaba Cloud
	132203: true, // Tencent Cloud
	46562:  true, // Performive
	29802:  true, // HIVELOCITY
	22612:  true, // Namecheap hosting
	136787: true, // TEFINCOM (NordVPN)
	212742: true, // Surfshark-related
	39351:  true, // 31173 Services (Mullvad)
	43350:  true, // NForce
	49981:  true, // WorldStream
	50673:  true, // Serverius
	62240:  true, // Clouvider
	3223:   true, // Voxility
	51852:  true, // Private Layer
	197540: true, // netcup
	206264: true, // Amarutu
	210644: true, // AEZA
	44477:  true, // Stark Industries
	209588: true, // Flyservers
	35916:  true, // MULTA / NordVPN
}
