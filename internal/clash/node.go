package clash

// ProxyNode is the internal normalized proxy representation.
type ProxyNode struct {
	Name     string
	Type     string // ss, vmess, vless, trojan, hysteria2, tuic, anytls
	Server   string
	Port     int
	UUID     string
	Password string
	Method   string

	TLS         bool
	SNI         string
	ALPN        []string
	SkipVerify  bool
	Fingerprint string
	Reality     *RealityOpts

	Network     string // tcp, ws, grpc, http, h2, quic
	WSPath      string
	WSHost      string
	GRPCService string
	HTTPHost    string
	HTTPPath    string

	AlterID        int
	Security       string // vmess cipher / vless security
	Flow           string
	PacketEncoding string

	// hysteria2
	Obfs         string
	ObfsPassword string
	UpMbps       int
	DownMbps     int

	// tuic
	CongestionControl string
	UDPRelayMode      string
}

type RealityOpts struct {
	PublicKey string
	ShortID   string
}
