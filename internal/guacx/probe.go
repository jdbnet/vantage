package guacx

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/wwt/guac"
)

// Info is what a guacd says about itself before a session is opened.
type Info struct {
	// Version is the Guacamole protocol version, such as 1.5.0. Empty for a
	// guacd too old to announce one.
	Version string
	RDP     bool
	VNC     bool
	Latency time.Duration
}

const probeTimeout = 5 * time.Second

// Probe checks that addr is a guacd and which display protocols it has loaded.
// It asks guacd to describe a connection and never opens one.
func Probe(addr string) (Info, error) {
	var info Info
	version, latency, err := selectProtocol(addr, "rdp")
	if err == nil {
		info.RDP, info.Version, info.Latency = true, version, latency
	}
	version, latency, vncErr := selectProtocol(addr, "vnc")
	if vncErr == nil {
		info.VNC, info.Version, info.Latency = true, version, latency
	}
	if !info.RDP && !info.VNC {
		return info, err
	}
	return info, nil
}

func dial(addr string, deadline time.Duration) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", addr, probeTimeout)
	if err != nil {
		return nil, fmt.Errorf("could not connect: %w", err)
	}
	if err := conn.SetDeadline(time.Now().Add(deadline)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func selectProtocol(addr, protocol string) (string, time.Duration, error) {
	start := time.Now()
	conn, err := dial(addr, probeTimeout)
	if err != nil {
		return "", 0, err
	}
	defer conn.Close()
	stream := guac.NewStream(conn, probeTimeout)
	if _, err := stream.Write(guac.NewInstruction("select", protocol).Byte()); err != nil {
		return "", 0, err
	}
	args, err := stream.AssertOpcode("args")
	if err != nil {
		return "", 0, fmt.Errorf("something answered, but not as guacd: %w", err)
	}
	version := ""
	if len(args.Args) > 0 {
		if v, ok := strings.CutPrefix(args.Args[0], "VERSION_"); ok {
			version = strings.ReplaceAll(v, "_", ".")
		}
	}
	return version, time.Since(start), nil
}

// DriveReport is what guacd could do with an RDP drive folder.
type DriveReport struct {
	// Listed is true once guacd returned the folder's contents.
	Listed bool
	// SeesProbe is true when the file named by the caller is in that listing,
	// so guacd and the caller are looking at the same folder.
	SeesProbe bool
	// Wrote is true when guacd accepted a new file into the folder.
	Wrote bool
	// WriteError is guacd's reason for refusing that file.
	WriteError string
}

// TEST-NET-1 never answers, which keeps the session alive for long enough to
// use its drive without any RDP server.
const driveProbeHost = "192.0.2.1"

// The race above can still be lost, and guacd occasionally goes quiet
// part-way through a transfer, so a check that stalls gets a new session.
const (
	// Sessions guacd may leave untold about the drive before giving up.
	driveAnnounceAttempts = 6
	// Longest wait for each step. Every one normally takes milliseconds.
	driveStepTimeout = 2 * time.Second
)

var (
	errNotAnnounced = errors.New("guacd did not announce the drive")
	errStalled      = errors.New("guacd stopped responding")
)

// ProbeDrive opens an RDP session to nowhere with drivePath shared, and works
// the drive over the Guacamole object protocol as a browser would: it lists the
// folder, looks for probe, and writes reply into it.
func ProbeDrive(addr, drivePath, probe, reply string, content []byte) (report DriveReport, err error) {
	unannounced, stalled := 0, 0
	for {
		report, err = probeDrive(addr, drivePath, probe, reply, content)
		switch {
		case errors.Is(err, errNotAnnounced):
			if unannounced++; unannounced < driveAnnounceAttempts {
				continue
			}
		case errors.Is(err, errStalled):
			// A folder guacd cannot open looks the same, so these tries are limited.
			if stalled++; stalled < 3 {
				continue
			}
		}
		return report, err
	}
}

func probeDrive(addr, drivePath, probe, reply string, content []byte) (DriveReport, error) {
	var report DriveReport
	conn, err := dial(addr, 15*time.Second)
	if err != nil {
		return report, err
	}
	defer conn.Close()
	stream := guac.NewStream(conn, 10*time.Second)
	cfg := buildConfig(Params{
		GuacdAddr:   addr,
		Protocol:    "rdp",
		Hostname:    driveProbeHost,
		Port:        3389,
		Width:       640,
		Height:      480,
		EnableDrive: true,
		DrivePath:   drivePath,
		DriveName:   "Vantage",
	})
	// A check must not leave new folders behind in guacd.
	cfg.Parameters["create-drive-path"] = "false"
	// guacd (seen in 1.6.0) can announce the drive before it has recorded who
	// owns the session, and then nobody is told about it. Having it send a
	// Wake-on-LAN packet to its own loopback first makes that rare.
	cfg.Parameters["wol-send-packet"] = "true"
	cfg.Parameters["wol-mac-addr"] = "02:00:00:00:00:01"
	cfg.Parameters["wol-broadcast-addr"] = "127.0.0.1"
	if err := stream.Handshake(cfg); err != nil {
		return report, fmt.Errorf("guacd handshake: %w", err)
	}

	send := func(opcode string, args ...string) error {
		_, err := stream.Write(guac.NewInstruction(opcode, args...).Byte())
		return err
	}
	const (
		upload   = "1"
		listType = "application/vnd.glyptodon.guacamole.stream-index+json"
	)
	var (
		object   string
		download string
		listing  []byte
		uploaded bool
	)
	// guacd says nothing about a folder it cannot open, so no wait is open-ended.
	watchdog := time.AfterFunc(driveStepTimeout, func() { _ = conn.Close() })
	defer watchdog.Stop()
	for {
		ins, err := guac.ReadOne(stream)
		if err != nil {
			if object == "" {
				return report, driveErr(report, fmt.Errorf("%w: %w", errNotAnnounced, err))
			}
			// The read error is only our own watchdog closing the connection.
			return report, driveErr(report, errStalled)
		}
		switch ins.Opcode {
		case "filesystem":
			if len(ins.Args) == 0 {
				continue
			}
			object = ins.Args[0]
			watchdog.Reset(driveStepTimeout)
			if err := send("get", object, "/"); err != nil {
				return report, err
			}
		case "body":
			// body,object,stream,mimetype,name
			if len(ins.Args) < 3 || ins.Args[2] != listType {
				continue
			}
			download = ins.Args[1]
			watchdog.Reset(driveStepTimeout)
			if err := send("ack", download, "OK", "0"); err != nil {
				return report, err
			}
		case "blob":
			if len(ins.Args) < 2 || ins.Args[0] != download {
				continue
			}
			data, err := base64.StdEncoding.DecodeString(ins.Args[1])
			if err != nil {
				return report, fmt.Errorf("guacd sent an unreadable listing: %w", err)
			}
			listing = append(listing, data...)
			watchdog.Reset(driveStepTimeout)
			if err := send("ack", download, "OK", "0"); err != nil {
				return report, err
			}
		case "end":
			if len(ins.Args) < 1 || ins.Args[0] != download {
				continue
			}
			var index map[string]string
			if err := json.Unmarshal(listing, &index); err != nil {
				return report, fmt.Errorf("guacd sent an unreadable listing: %w", err)
			}
			report.Listed = true
			_, report.SeesProbe = index["/"+probe]
			if !report.SeesProbe {
				_ = send("disconnect")
				return report, nil
			}
			watchdog.Reset(driveStepTimeout)
			if err := send("put", object, upload, "text/plain", "/"+reply); err != nil {
				return report, err
			}
		case "ack":
			// ack,stream,message,status
			if len(ins.Args) < 3 || ins.Args[0] != upload {
				continue
			}
			if ins.Args[2] != "0" {
				report.WriteError = ins.Args[1]
				_ = send("disconnect")
				return report, nil
			}
			watchdog.Reset(driveStepTimeout)
			if !uploaded {
				uploaded = true
				if err := send("blob", upload, base64.StdEncoding.EncodeToString(content)); err != nil {
					return report, err
				}
				continue
			}
			report.Wrote = true
			_ = send("end", upload)
			_ = send("disconnect")
			return report, nil
		case "sync":
			if err := send("sync", ins.Args...); err != nil {
				return report, err
			}
		case "error":
			msg := "guacd ended the session"
			if len(ins.Args) > 0 {
				msg = ins.Args[0]
			}
			return report, driveErr(report, errors.New(msg))
		case "disconnect":
			return report, driveErr(report, errors.New("guacd ended the session"))
		}
	}
}

// driveErr explains a session that ended before the drive had been checked.
func driveErr(report DriveReport, err error) error {
	if !report.Listed {
		return fmt.Errorf("guacd did not share the folder: %w", err)
	}
	return fmt.Errorf("guacd stopped part-way through: %w", err)
}
