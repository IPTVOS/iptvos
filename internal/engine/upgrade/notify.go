package upgrade

import (
	"net"
	"os"
	"strconv"
)

// NotifyReady tells systemd (Type=notify; NotifyAccess=all, since after an
// upgrade the main process is a new one) that this process is the service's
// main process and ready. Without NOTIFY_SOCKET it does nothing.
func NotifyReady() error {
	return notify("MAINPID=" + strconv.Itoa(os.Getpid()) + "\nREADY=1")
}

func notify(state string) error {
	path := os.Getenv("NOTIFY_SOCKET")
	if path == "" {
		return nil
	}
	if path[0] == '@' { // abstract socket (Linux)
		path = "\x00" + path[1:]
	}
	c, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Write([]byte(state))
	return err
}
