package main

// retiredMobileAPKKeys configured the self-hosted Android APK download. The web portal now
// links to the app stores (MOBILE_ANDROID_STORE_URL, MOBILE_IOS_STORE_URL) instead.
var retiredMobileAPKKeys = map[string]bool{
	"MOBILE_APK_PATH":    true,
	"MOBILE_APK_URL":     true,
	"MOBILE_APP_VERSION": true,
}

func retireMobileAPK(env *envFile) []string {
	var removed []string
	for _, key := range env.keys() {
		if retiredMobileAPKKeys[key] {
			env.Remove(key)
			removed = append(removed, key)
		}
	}
	return removed
}
