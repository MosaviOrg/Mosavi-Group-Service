package req

// UserAgentInfo is the information parsed from the User-Agent
type UserAgentInfo struct {
	Version      string `json:"version"`      // app version number, such as "1.7.0"
	Build        string `json:"build"`        // build number, such as "264"
	OS           string `json:"os"`           // operating system, such as "ios"
	OSVersion    string `json:"osVersion"`    // system version, such as "18.4"
	Device       string `json:"device"`       // device model, such as "iPhone15,2"
	Resolution   string `json:"resolution"`   // screen resolution, such as "1179*2556"
	Env          string `json:"env"`          // environment identifier, such as "98"
	Language     string `json:"language"`     // language, such as "zh-Hans"
	AppName      string `json:"appName"`      // app name, such as "Mosavi"
	BuildConfig  string `json:"buildConfig"`  // build configuration, such as "Release"
	TimeZoneID   string `json:"timeZoneId"`   // time zone ID, such as "Asia/Tokyo"
	TimeZone     string `json:"timeZone"`     // time zone offset, such as "UTC+09:00"
	RawUserAgent string `json:"rawUserAgent"` // raw User-Agent string
}

// VersionNumberRequestBody is the version number validation request body (used by the middleware to extract versionNumber)
type VersionNumberRequestBody struct {
	VersionNumber AdminOperationVersionNumber `json:"versionNumber"`
}

// VersionCheck is a version number check item
type VersionCheck struct {
	Field    string // field name
	Expected int64  // expected value
	Actual   int64  // actual value
}
