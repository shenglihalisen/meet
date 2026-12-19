package ice

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"

)

type Server struct {
	URLs           []string    `json:"urls"`
	Username       string      `json:"username,omitempty"`
	Credential     interface{} `json:"credential,omitempty"`
	CredentialType string      `json:"credentialType,omitempty"`

	// ClientsOnly offers the server to clients without using it for the
	// server's own side of a connection.  A relay may be reachable from
	// clients over a transport that is bad from where the SFU runs -- UDP
	// from a foreign address into a Russian network is throttled, while
	// the same UDP from clients inside it is fine.  (Sozvon)
	ClientsOnly bool `json:"clientsOnly,omitempty"`
}

func getServer(server Server) (webrtc.ICEServer, error) {
	s := webrtc.ICEServer{
		URLs:       server.URLs,
		Username:   server.Username,
		Credential: server.Credential,
	}
	switch server.CredentialType {
	case "", "password":
		s.CredentialType = webrtc.ICECredentialTypePassword
	case "oauth":
		s.CredentialType = webrtc.ICECredentialTypeOauth
	case "hmac-sha1":
		cred, ok := server.Credential.(string)
		if !ok {
			return webrtc.ICEServer{},
				errors.New("credential is not a string")
		}
		ts := time.Now().Unix() + 86400
		var username string
		if server.Username == "" {
			username = fmt.Sprintf("%d", ts)
		} else {
			username = fmt.Sprintf("%d:%s", ts, server.Username)
		}
		mac := hmac.New(sha1.New, []byte(cred))
		mac.Write([]byte(username))
		buf := strings.Builder{}
		e := base64.NewEncoder(base64.StdEncoding, &buf)
		e.Write(mac.Sum(nil))
		e.Close()
		s.Username = username
		s.Credential = buf.String()
		s.CredentialType = webrtc.ICECredentialTypePassword
	default:
		return webrtc.ICEServer{}, errors.New("unsupported credential type")
	}
	return s, nil
}

var ICEFilename string

type configuration struct {
	conf      webrtc.Configuration
	client    webrtc.Configuration // what clients are told (Sozvon)
	timestamp time.Time
}

var conf atomic.Value

func Update() *configuration {
	now := time.Now()
	var cf webrtc.Configuration
	var clientServers []webrtc.ICEServer

	if ICEFilename != "" {
		file, err := os.Open(ICEFilename)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				log.Printf("Open %v: %v", ICEFilename, err)
			}
		} else {
			defer file.Close()
			d := json.NewDecoder(file)
			var servers []Server
			err = d.Decode(&servers)
			if err != nil {
				log.Printf("Get ICE configuration: %v", err)
			}
			for _, s := range servers {
				ss, err := getServer(s)
				if err != nil {
					log.Printf("parse ICE server: %v", err)
					continue
				}
				clientServers = append(clientServers, ss)
				if !s.ClientsOnly {
					cf.ICEServers = append(cf.ICEServers, ss)
				}
			}
		}
	}

	client := cf
	client.ICEServers = clientServers

	iceConf := configuration{
		conf:      cf,
		client:    client,
		timestamp: now,
	}
	conf.Store(&iceConf)
	return &iceConf
}

func current() *configuration {
	conf, ok := conf.Load().(*configuration)
	if !ok || time.Since(conf.timestamp) > 5*time.Minute {
		conf = Update()
	} else if time.Since(conf.timestamp) > 2*time.Minute {
		go Update()
	}
	return conf
}

// ICEConfiguration returns the configuration for the server's own side of
// a connection.
func ICEConfiguration() *webrtc.Configuration {
	return &current().conf
}

// ClientICEConfiguration returns the configuration to hand to clients.  It
// differs from ICEConfiguration by the servers marked clientsOnly.  (Sozvon)
func ClientICEConfiguration() *webrtc.Configuration {
	return &current().client
}
