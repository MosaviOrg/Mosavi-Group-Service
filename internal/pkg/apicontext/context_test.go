package apicontext

import (
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
)

func TestParseUserAgent(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected req.UserAgentInfo
	}{
		{
			name:  "Complete User-Agent string",
			input: "Version/1.7.0 Build/264 OS/ios OSVersion/18.4 Device/iPhone15,2 Resolution/1179*2556 Env/98 Language/zh-Hans AppName/Mosavi BuildConfig/Release TimeZoneID/Asia/Tokyo TimeZone/UTC+09:00",
			expected: req.UserAgentInfo{
				Version:      "1.7.0",
				Build:        "264",
				OS:           "ios",
				OSVersion:    "18.4",
				Device:       "iPhone15,2",
				Resolution:   "1179*2556",
				Env:          "98",
				Language:     "zh-Hans",
				AppName:      "Mosavi",
				BuildConfig:  "Release",
				TimeZoneID:   "Asia/Tokyo",
				TimeZone:     "UTC+09:00",
				RawUserAgent: "Version/1.7.0 Build/264 OS/ios OSVersion/18.4 Device/iPhone15,2 Resolution/1179*2556 Env/98 Language/zh-Hans AppName/Mosavi BuildConfig/Release TimeZoneID/Asia/Tokyo TimeZone/UTC+09:00",
			},
		},
		{
			name:  "User-Agent with some fields",
			input: "Version/1.0.0 OS/android Device/Pixel5",
			expected: req.UserAgentInfo{
				Version:      "1.0.0",
				OS:           "android",
				Device:       "Pixel5",
				RawUserAgent: "Version/1.0.0 OS/android Device/Pixel5",
			},
		},
		{
			name:  "Version information only",
			input: "Version/2.0.0",
			expected: req.UserAgentInfo{
				Version:      "2.0.0",
				RawUserAgent: "Version/2.0.0",
			},
		},
		{
			name:  "Empty string",
			input: "",
			expected: req.UserAgentInfo{
				RawUserAgent: "",
			},
		},
		{
			name:  "Malformed key-value pair (missing slash)",
			input: "Version 1.0.0 OS/ios",
			expected: req.UserAgentInfo{
				OS:           "ios",
				RawUserAgent: "Version 1.0.0 OS/ios",
			},
		},
		{
			name:  "User-Agent with extra spaces",
			input: "  Version/1.0.0   OS/ios  Device/iPhone14  ",
			expected: req.UserAgentInfo{
				Version:      "1.0.0",
				OS:           "ios",
				Device:       "iPhone14",
				RawUserAgent: "  Version/1.0.0   OS/ios  Device/iPhone14  ",
			},
		},
		{
			name:  "Unknown keys are ignored",
			input: "Version/1.0.0 UnknownKey/value OS/ios",
			expected: req.UserAgentInfo{
				Version:      "1.0.0",
				OS:           "ios",
				RawUserAgent: "Version/1.0.0 UnknownKey/value OS/ios",
			},
		},
		{
			name:  "Value contains special characters",
			input: "Version/1.0.0-beta Language/zh-Hans-CN TimeZone/UTC+08:00",
			expected: req.UserAgentInfo{
				Version:      "1.0.0-beta",
				Language:     "zh-Hans-CN",
				TimeZone:     "UTC+08:00",
				RawUserAgent: "Version/1.0.0-beta Language/zh-Hans-CN TimeZone/UTC+08:00",
			},
		},
		{
			name:  "Key-value pair with an empty value",
			input: "Version/ OS/ios Build/",
			expected: req.UserAgentInfo{
				OS:           "ios",
				RawUserAgent: "Version/ OS/ios Build/",
			},
		},
		{
			name:  "Android device example",
			input: "Version/1.5.2 Build/150 OS/android OSVersion/13 Device/SM-G998B Language/en AppName/Mosavi",
			expected: req.UserAgentInfo{
				Version:      "1.5.2",
				Build:        "150",
				OS:           "android",
				OSVersion:    "13",
				Device:       "SM-G998B",
				Language:     "en",
				AppName:      "Mosavi",
				RawUserAgent: "Version/1.5.2 Build/150 OS/android OSVersion/13 Device/SM-G998B Language/en AppName/Mosavi",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseUserAgent(tt.input)

			// Verify all fields
			if result.Version != tt.expected.Version {
				t.Errorf("Version = %v, want %v", result.Version, tt.expected.Version)
			}
			if result.Build != tt.expected.Build {
				t.Errorf("Build = %v, want %v", result.Build, tt.expected.Build)
			}
			if result.OS != tt.expected.OS {
				t.Errorf("OS = %v, want %v", result.OS, tt.expected.OS)
			}
			if result.OSVersion != tt.expected.OSVersion {
				t.Errorf("OSVersion = %v, want %v", result.OSVersion, tt.expected.OSVersion)
			}
			if result.Device != tt.expected.Device {
				t.Errorf("Device = %v, want %v", result.Device, tt.expected.Device)
			}
			if result.Resolution != tt.expected.Resolution {
				t.Errorf("Resolution = %v, want %v", result.Resolution, tt.expected.Resolution)
			}
			if result.Env != tt.expected.Env {
				t.Errorf("Env = %v, want %v", result.Env, tt.expected.Env)
			}
			if result.Language != tt.expected.Language {
				t.Errorf("Language = %v, want %v", result.Language, tt.expected.Language)
			}
			if result.AppName != tt.expected.AppName {
				t.Errorf("AppName = %v, want %v", result.AppName, tt.expected.AppName)
			}
			if result.BuildConfig != tt.expected.BuildConfig {
				t.Errorf("BuildConfig = %v, want %v", result.BuildConfig, tt.expected.BuildConfig)
			}
			if result.TimeZoneID != tt.expected.TimeZoneID {
				t.Errorf("TimeZoneID = %v, want %v", result.TimeZoneID, tt.expected.TimeZoneID)
			}
			if result.TimeZone != tt.expected.TimeZone {
				t.Errorf("TimeZone = %v, want %v", result.TimeZone, tt.expected.TimeZone)
			}
			if result.RawUserAgent != tt.expected.RawUserAgent {
				t.Errorf("RawUserAgent = %v, want %v", result.RawUserAgent, tt.expected.RawUserAgent)
			}
		})
	}
}

// TestParseUserAgentEdgeCases tests the edge cases
func TestParseUserAgentEdgeCases(t *testing.T) {
	tests := []struct {
		name  string
		input string
		check func(*testing.T, req.UserAgentInfo)
	}{
		{
			name:  "Key-value pair with multiple slashes",
			input: "Version/1.0.0/extra OS/ios",
			check: func(t *testing.T, result req.UserAgentInfo) {
				// SplitN(part, "/", 2) splits "Version/1.0.0/extra" into ["Version", "1.0.0/extra"]
				if result.Version != "1.0.0/extra" {
					t.Errorf("Version = %v, want %v", result.Version, "1.0.0/extra")
				}
				if result.OS != "ios" {
					t.Errorf("OS = %v, want %v", result.OS, "ios")
				}
			},
		},
		{
			name:  "Key without value (only one slash at the end)",
			input: "Version/",
			check: func(t *testing.T, result req.UserAgentInfo) {
				// The value will be an empty string
				if result.Version != "" {
					t.Errorf("Version = %v, want empty string", result.Version)
				}
			},
		},
		{
			name:  "Consecutive spaces",
			input: "Version/1.0.0    OS/ios     Device/iPhone",
			check: func(t *testing.T, result req.UserAgentInfo) {
				if result.Version != "1.0.0" {
					t.Errorf("Version = %v, want %v", result.Version, "1.0.0")
				}
				if result.OS != "ios" {
					t.Errorf("OS = %v, want %v", result.OS, "ios")
				}
				if result.Device != "iPhone" {
					t.Errorf("Device = %v, want %v", result.Device, "iPhone")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseUserAgent(tt.input)
			tt.check(t, result)
		})
	}
}
