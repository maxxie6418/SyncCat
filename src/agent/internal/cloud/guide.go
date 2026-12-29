package cloud

import "errors"

// Only fixed setup pages may be opened. Never forward a form field or URL
// supplied by the webview to the system browser.
func openGuide(id string) (bool, error) {
	var link string
	switch id {
	case "google-personal":
		link = "https://console.cloud.google.com/auth/overview/personal"
	case "google-drive-api":
		link = "https://console.cloud.google.com/flows/enableapi?apiid=drive.googleapis.com"
	case "google-clients":
		link = "https://console.cloud.google.com/auth/clients"
	case "dropbox-create":
		link = "https://www.dropbox.com/developers/apps/create"
	case "dropbox-apps":
		link = "https://www.dropbox.com/developers/apps"
	default:
		return false, errors.New("不支持此教程链接。")
	}
	if browserLaunch(link) != nil {
		return false, errors.New("无法打开默认浏览器，请复制网址手动访问。\n" + link)
	}
	return true, nil
}
