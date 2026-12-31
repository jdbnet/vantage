package main

import (
	"errors"
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// OpenTunnel opens a forwarded port in the system browser. It takes only a
// port, so the web view cannot use it to open any other address.
func (d *Desktop) OpenTunnel(port int) error {
	if port < 1 || port > 65535 {
		return errors.New("invalid port")
	}
	app := application.Get()
	if app == nil {
		return errors.New("desktop shell not ready")
	}
	return app.Browser.OpenURL(fmt.Sprintf("http://127.0.0.1:%d", port))
}
