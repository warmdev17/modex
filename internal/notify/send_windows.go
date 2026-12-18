//go:build windows

package notify

import (
	"context"
	"os"
	"os/exec"
	"time"
)

func findPowerShellBinary() string {
	for _, name := range []string{"powershell.exe", "pwsh.exe", "pwsh"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

func detectOSBackend() Capabilities {
	if bin := findPowerShellBinary(); bin != "" {
		return Capabilities{
			NativeOS: true,
			Backend:  "toast",
		}
	}
	return Capabilities{}
}

const windowsToastScript = `
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
$title = [System.Security.SecurityElement]::Escape($env:MODEX_NOTIFY_TITLE)
$body  = [System.Security.SecurityElement]::Escape($env:MODEX_NOTIFY_BODY)
$audio = if ($env:MODEX_NOTIFY_SOUND -eq '1') { '' } else { "<audio silent='true'/>" }
$xmlStr = "<toast><visual><binding template='ToastText02'><text id='1'>$title</text><text id='2'>$body</text></binding></visual>$audio</toast>"
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml($xmlStr)
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('Modex').Show($toast)
`

func sendOSNotification(ctx context.Context, req Request) error {
	bin := findPowerShellBinary()
	if bin == "" {
		return ErrUnsupported
	}
	callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	soundVal := "0"
	if req.Sound {
		soundVal = "1"
	}
	cmd := exec.CommandContext(
		callCtx,
		bin,
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-Command", windowsToastScript,
	)
	cmd.Env = append(
		os.Environ(),
		"MODEX_NOTIFY_TITLE="+req.Title,
		"MODEX_NOTIFY_BODY="+req.Body,
		"MODEX_NOTIFY_SOUND="+soundVal,
	)
	return cmd.Run()
}
