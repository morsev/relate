package db

import (
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSHConfig configures an optional SSH bastion tunnel for reaching private databases.
type SSHConfig struct {
	Host           string `json:"host"`
	Port           int    `json:"port,omitempty"`
	User           string `json:"user"`
	Password       string `json:"password,omitempty"`
	PrivateKeyPath string `json:"privateKeyPath,omitempty"`
	PrivateKeyPEM  string `json:"privateKeyPem,omitempty"`
	Passphrase     string `json:"passphrase,omitempty"`
	RemoteHost     string `json:"remoteHost"`
	RemotePort     int    `json:"remotePort"`
}

// SSHTunnel forwards a local loopback port to a remote database endpoint over SSH.
type SSHTunnel struct {
	client   *ssh.Client
	listener net.Listener
	remote   string
	closeMu  sync.Mutex
	closed   bool
}

// OpenSSHTunnel establishes an SSH connection and starts a local TCP forwarder on 127.0.0.1:0.
func OpenSSHTunnel(cfg SSHConfig) (*SSHTunnel, error) {
	if cfg.Host == "" || cfg.User == "" || cfg.RemoteHost == "" || cfg.RemotePort <= 0 {
		return nil, fmt.Errorf("ssh tunnel requires host, user, remoteHost, and remotePort")
	}
	port := cfg.Port
	if port <= 0 {
		port = 22
	}

	var auths []ssh.AuthMethod
	if cfg.PrivateKeyPEM != "" || cfg.PrivateKeyPath != "" {
		var keyBytes []byte
		var err error
		if cfg.PrivateKeyPEM != "" {
			keyBytes = []byte(cfg.PrivateKeyPEM)
		} else {
			keyBytes, err = os.ReadFile(cfg.PrivateKeyPath)
			if err != nil {
				return nil, fmt.Errorf("read ssh key: %w", err)
			}
		}
		var signer ssh.Signer
		if cfg.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(cfg.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, fmt.Errorf("parse ssh key: %w", err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}
	if cfg.Password != "" {
		auths = append(auths, ssh.Password(cfg.Password))
	}
	if len(auths) == 0 {
		return nil, fmt.Errorf("ssh tunnel requires password or private key")
	}

	sshCfg := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            auths,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         10 * time.Second,
	}

	bastionAddr := fmt.Sprintf("%s:%d", cfg.Host, port)
	client, err := ssh.Dial("tcp", bastionAddr, sshCfg)
	if err != nil {
		return nil, fmt.Errorf("ssh dial %s: %w", bastionAddr, err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ssh local listen: %w", err)
	}

	t := &SSHTunnel{
		client:   client,
		listener: ln,
		remote:   fmt.Sprintf("%s:%d", cfg.RemoteHost, cfg.RemotePort),
	}
	go t.serve()
	return t, nil
}

// LocalAddr returns the local loopback "127.0.0.1:<port>" endpoint to point DB drivers at.
func (t *SSHTunnel) LocalAddr() string {
	return t.listener.Addr().String()
}

// Close tears down the local listener and SSH session.
func (t *SSHTunnel) Close() error {
	t.closeMu.Lock()
	defer t.closeMu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	_ = t.listener.Close()
	return t.client.Close()
}

func (t *SSHTunnel) serve() {
	for {
		localConn, err := t.listener.Accept()
		if err != nil {
			return
		}
		go func(lc net.Conn) {
			defer lc.Close()
			rc, err := t.client.Dial("tcp", t.remote)
			if err != nil {
				return
			}
			defer rc.Close()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(rc, lc); done <- struct{}{} }()
			go func() { _, _ = io.Copy(lc, rc); done <- struct{}{} }()
			<-done
		}(localConn)
	}
}
