package hyperv

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/alexbrainman/sspi"
	"github.com/alexbrainman/sspi/negotiate"
	"github.com/google/uuid"
	"github.com/yusufpapurcu/wmi"
	"golang.org/x/sys/windows/registry"
)

// A live identity check needs no disk inventory, VHD metadata or PS startup.
func (PowerShell) runningVM(id, name string) bool {
	if len(id) != 36 || uuid.Validate(id) != nil || name == "" {
		return false
	}
	var v []struct {
		ElementName  string
		EnabledState uint16
	}
	err := wmi.QueryNamespace("SELECT ElementName, EnabledState FROM Msvm_ComputerSystem WHERE Name='"+id+"'", &v, `root\virtualization\v2`)
	return err == nil && len(v) == 1 && v[0].ElementName == name && v[0].EnabledState == 2
}

// VMConnect authenticates the local service before X.224. The browser never
// selects the host or PCB. Only connect to loopback and pin the VMMS store.
func localVMMS(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("缺少 VMMS 证书")
	}
	cert := cs.PeerCertificates[0]
	// Windows uses a SHA-1 thumbprint as a store index, not as a TLS signature.
	path := fmt.Sprintf(`SOFTWARE\Microsoft\Cryptography\Services\vmms\SystemCertificates\My\Certificates\%X`, sha1.Sum(cert.Raw))
	k, e := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if e != nil {
		return fmt.Errorf("VMMS 证书与本机不符: %w", e)
	}
	defer k.Close()
	blob, _, e := k.GetBinaryValue("Blob")
	if e != nil || !bytes.Contains(blob, cert.Raw) {
		return errors.New("VMMS 证书校验失败")
	}
	return nil
}

type negoItem struct {
	Token []byte `asn1:"explicit,tag:0"`
}
type tsRequest struct {
	Version int        `asn1:"explicit,tag:0"`
	Nego    []negoItem `asn1:"optional,explicit,tag:1"`
	Auth    []byte     `asn1:"optional,explicit,tag:2"`
	Binding []byte     `asn1:"optional,explicit,tag:3"`
	Code    int64      `asn1:"optional,explicit,tag:4"`
	Nonce   []byte     `asn1:"optional,explicit,tag:5"`
}

func writeTS(w io.Writer, q tsRequest) error {
	q.Version = 6
	b, e := asn1.Marshal(q)
	if e != nil {
		return e
	}
	_, e = w.Write(b)
	return e
}
func readTS(r io.Reader) (tsRequest, error) {
	var q tsRequest
	var h [4]byte
	if _, e := io.ReadFull(r, h[:2]); e != nil {
		return q, e
	}
	n := int(h[1])
	off := 2
	if h[0] != 0x30 || n > 130 || n == 128 {
		return q, errors.New("VMConnect 认证响应异常")
	}
	if n > 128 {
		off += n - 128
		if _, e := io.ReadFull(r, h[2:off]); e != nil {
			return q, e
		}
		n = 0
		for _, v := range h[2:off] {
			n = n*256 + int(v)
		}
	}
	b := make([]byte, n+off)
	copy(b, h[:off])
	if _, e := io.ReadFull(r, b[off:]); e != nil {
		return q, e
	}
	if _, e := asn1.Unmarshal(b, &q); e != nil {
		return q, e
	}
	if q.Code != 0 || q.Version < 5 || q.Version > 6 {
		return q, fmt.Errorf("VMConnect 认证失败 %x v%d", uint32(q.Code), q.Version)
	}
	return q, nil
}

// MS-CSSP: bind both directions to the TLS public key and a per-session nonce.
// No delegatable credentials are needed for a basic Hyper-V console.
func vmSSO(c *tls.Conn, hostname string) error {
	var spki struct {
		Algorithm asn1.RawValue
		Key       asn1.BitString
	}
	if _, e := asn1.Unmarshal(c.ConnectionState().PeerCertificates[0].RawSubjectPublicKeyInfo, &spki); e != nil {
		return e
	}
	nonce := make([]byte, 32)
	if _, e := rand.Read(nonce); e != nil {
		return e
	}
	hash := func(direction string) []byte {
		h := sha256.New()
		h.Write([]byte("CredSSP " + direction + " Binding Hash\x00"))
		h.Write(nonce)
		h.Write(spki.Key.Bytes)
		return h.Sum(nil)
	}
	cred, e := negotiate.AcquireCurrentUserCredentials()
	if e != nil {
		return e
	}
	defer cred.Release()
	sec, tok, e := negotiate.NewClientContextWithFlags(cred, "Microsoft Virtual Console Service/"+hostname, sspi.ISC_REQ_MUTUAL_AUTH|sspi.ISC_REQ_USE_SESSION_KEY|sspi.ISC_REQ_CONFIDENTIALITY|sspi.ISC_REQ_INTEGRITY)
	if e != nil {
		return e
	}
	defer sec.Release()
	done := false
	version := 0
	for range 6 {
		var q tsRequest
		if len(tok) > 0 {
			q.Nego = []negoItem{{tok}}
		}
		if done {
			q.Nonce = nonce
			q.Binding, e = sec.EncryptMessage(hash("Client-To-Server"), 0, 0)
			if e != nil {
				return e
			}
		}
		if e = writeTS(c, q); e != nil {
			return e
		}
		reply, e := readTS(c)
		if e != nil {
			return fmt.Errorf("VMConnect 协商: %w", e)
		}
		if version != 0 && version != reply.Version {
			return errors.New("认证协议版本已改变")
		}
		version = reply.Version
		if done {
			if len(reply.Binding) == 0 {
				return errors.New("缺少服务器绑定")
			}
			_, b, e := sec.DecryptMessage(reply.Binding, 0)
			if e != nil {
				return fmt.Errorf("服务器绑定解密: %w", e)
			}
			if !bytes.Equal(b, hash("Server-To-Client")) {
				return errors.New("服务器绑定不匹配")
			}
			// TSCredentials with empty TSPasswordCreds (domain, user, password).
			auth, e := sec.EncryptMessage([]byte{0x30, 0x17, 0xa0, 3, 2, 1, 1, 0xa1, 0x10, 4, 14, 0x30, 12, 0xa0, 2, 4, 0, 0xa1, 2, 4, 0, 0xa2, 2, 4, 0}, 0, 1)
			if e != nil {
				return e
			}
			return writeTS(c, tsRequest{Auth: auth, Nonce: nonce})
		}
		if len(reply.Nego) != 1 {
			return errors.New("无效的 VMConnect 协商令牌")
		}
		done, tok, e = sec.Update(reply.Nego[0].Token)
		if e != nil {
			return fmt.Errorf("SSPI: %w", e)
		}
	}
	return errors.New("认证轮次超限")
}
func openConsole(ctx context.Context, guid string) (net.Conn, error) {
	c, e := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp", "127.0.0.1:2179")
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			c.Close()
		}
	}()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, e = c.Write(preconnection(guid)); e != nil {
		return nil, e
	}
	host, e := os.Hostname()
	if e != nil {
		return nil, e
	}
	up := tls.Client(c, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: localVMMS})
	if e = up.HandshakeContext(ctx); e != nil {
		return nil, e
	}
	if e = vmSSO(up, host); e != nil {
		return nil, e
	}
	// VMConnect requires HYBRID even though the CredSSP exchange already ran.
	if _, e = up.Write([]byte{3, 0, 0, 19, 14, 224, 0, 0, 0, 0, 0, 1, 0, 8, 0, 2, 0, 0, 0}); e != nil {
		return nil, e
	}
	var reply [19]byte
	if _, e = io.ReadFull(up, reply[:]); e != nil {
		return nil, fmt.Errorf("X224: %w", e)
	}
	if reply[5] != 0xd0 || reply[11] != 2 || binary.LittleEndian.Uint32(reply[15:]) != 2 {
		return nil, fmt.Errorf("VMConnect 未确认控制台: %x", reply)
	}
	up.SetDeadline(time.Time{})
	ok = true
	return up, nil
}
