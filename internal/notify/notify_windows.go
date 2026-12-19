package notify

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"

	"hb/internal/store"
)

const (
	createNoWindow = 0x08000000 // the helper must not touch hb's console

	// A toast is shown in the name of a registered application. hb registers
	// itself for the current user the first time it notifies; where it cannot,
	// Windows PowerShell's own name is used.
	appID        = "Aetherfield.hb"
	appKey       = `Software\Classes\AppUserModelId\` + appID
	powershellID = `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`
)

// icon is hb's own drawing.
//
//go:embed icon.png
var icon []byte

// toastScript never changes: the texts come in the environment and are set as
// text nodes and attribute values, so nothing in them is run or read as XML.
const toastScript = `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
try {
  $null = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
  $null = [Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime]
  $xml = New-Object Windows.Data.Xml.Dom.XmlDocument
  $xml.LoadXml('<toast><visual><binding template="ToastGeneric"><text/><text/></binding></visual></toast>')
  $texts = $xml.GetElementsByTagName('text')
  $null = $texts.Item(0).AppendChild($xml.CreateTextNode([string]$env:HB_NOTIFY_TITLE))
  $null = $texts.Item(1).AppendChild($xml.CreateTextNode([string]$env:HB_NOTIFY_BODY))
  if ($env:HB_NOTIFY_LINK) {
    $xml.DocumentElement.SetAttribute('activationType', 'protocol')
    $xml.DocumentElement.SetAttribute('launch', $env:HB_NOTIFY_LINK)
  }
  $notifier = [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:HB_NOTIFY_APP)
  $setting = [string]$notifier.Setting # empty until the first toast of a new name
  if ($setting -and $setting -ne 'Enabled') { throw "Windows 关掉了通知（$setting）" }
  $notifier.Show([Windows.UI.Notifications.ToastNotification]::new($xml))
} catch {
  [Console]::Out.WriteLine($_.Exception.Message)
  exit 1
}`

func check(context.Context) error {
	_, err := powershell()
	return err
}

// powershell is Windows PowerShell 5.1, by its full path: PowerShell 7 has no
// WinRT types.
func powershell() (string, error) {
	path := filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("%w（找不到 %s）", ErrUnavailable, path)
	}
	return path, nil
}

func show(ctx context.Context, m Message) error {
	app := appID
	if register() != nil {
		app = powershellID
	}
	cmd, err := toast(ctx, app, m)
	if err != nil {
		return err
	}
	return run(ctx, cmd)
}

func toast(ctx context.Context, app string, m Message) (*exec.Cmd, error) {
	ps, err := powershell()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded(toastScript))
	cmd.Env = append(os.Environ(), "HB_NOTIFY_APP="+app, "HB_NOTIFY_TITLE="+m.Title, "HB_NOTIFY_BODY="+m.Body, "HB_NOTIFY_LINK="+m.Link)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd, nil
}

// register names hb to Windows: one key under HKEY_CURRENT_USER, which needs
// no administrator, and the icon in hb's own directory.
func register() error {
	home, err := store.Home()
	if err != nil {
		return err
	}
	path := filepath.Join(home, "icon.png")
	if old, err := os.ReadFile(path); err != nil || !bytes.Equal(old, icon) {
		if err := os.MkdirAll(home, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, icon, 0o600); err != nil {
			return err
		}
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, appKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("DisplayName", "hb"); err != nil {
		return err
	}
	return k.SetStringValue("IconUri", path)
}

// encoded is what -EncodedCommand takes: base64 of UTF-16LE.
func encoded(script string) string {
	var b []byte
	for _, u := range utf16.Encode([]rune(script)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return base64.StdEncoding.EncodeToString(b)
}
