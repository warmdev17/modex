//go:build windows

package notify

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const createNoWindowFlag = 0x08000000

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
$audio = if ($env:MODEX_NOTIFY_SOUND -eq '1' -and -not $env:MODEX_NOTIFY_SOUND_PATH) { '' } else { "<audio silent='true'/>" }
$toastOpen = '<toast>'
if ($env:MODEX_NOTIFY_LAUNCH_URI -and (Test-Path 'Registry::HKEY_CLASSES_ROOT\modex')) {
    $launchUri = [System.Security.SecurityElement]::Escape($env:MODEX_NOTIFY_LAUNCH_URI)
    $toastOpen = "<toast launch='$launchUri' activationType='protocol'>"
}
$xmlStr = "$toastOpen<visual><binding template='ToastText02'><text id='1'>$title</text><text id='2'>$body</text></binding></visual>$audio</toast>"
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml($xmlStr)
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('Modex').Show($toast)
if ($env:MODEX_NOTIFY_SOUND -eq '1' -and $env:MODEX_NOTIFY_SOUND_PATH) {
    try { (New-Object Media.SoundPlayer $env:MODEX_NOTIFY_SOUND_PATH).PlaySync() } catch {}
}
`

func sendOSNotification(ctx context.Context, req Request) error {
	bin := findPowerShellBinary()
	if bin == "" {
		return ErrUnsupported
	}
	callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	soundVal := "0"
	soundPathEnv := ""
	if req.Sound {
		soundVal = "1"
		if clean, ok := ValidateCustomSoundFile(req.SoundPath); ok && strings.EqualFold(filepath.Ext(clean), ".wav") {
			soundPathEnv = clean
		}
	}
	launchURI := SanitizeActivationURI(req.ActivationURI)
	cmd := exec.CommandContext(
		callCtx,
		bin,
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-Command", windowsToastScript,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindowFlag,
	}
	cmd.Env = append(
		os.Environ(),
		"MODEX_NOTIFY_TITLE="+req.Title,
		"MODEX_NOTIFY_BODY="+req.Body,
		"MODEX_NOTIFY_SOUND="+soundVal,
		"MODEX_NOTIFY_SOUND_PATH="+soundPathEnv,
		"MODEX_NOTIFY_LAUNCH_URI="+launchURI,
	)
	return cmd.Run()
}
