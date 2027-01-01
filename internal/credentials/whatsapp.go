package credentials

// WhatsAppGraphAPIVersion is the one Graph API version the WhatsApp Business
// Cloud credential's probe and the WhatsApp node call. Meta answers a call to
// a version it has retired as the oldest version still available, so an old
// pin keeps working, with whatever that version changed. Meta serves v25.0
// until July 2028. Change it here and both move together.
const WhatsAppGraphAPIVersion = "v25.0"

// WhatsAppGraphAPIRoot is the Graph API at WhatsAppGraphAPIVersion, with no
// trailing slash.
const WhatsAppGraphAPIRoot = "https://graph.facebook.com/" + WhatsAppGraphAPIVersion

// WhatsAppMediaHost is the host Meta's media URLs name. A media ID resolves,
// through the Graph API, to a short-lived URL on this host, and the file is
// only handed out to a request that carries the same access token.
const WhatsAppMediaHost = "lookaside.fbsbx.com"

// WhatsAppDefaultDomains holds the token to the Graph API and to the host
// Meta serves media from, when the author saved no allowlist.
var WhatsAppDefaultDomains = []string{"graph.facebook.com", WhatsAppMediaHost}
