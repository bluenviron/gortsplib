// Package srtpcontext contains a SRTP context that can be created from or converted into a key-exchange message.
package srtpcontext

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"

	"github.com/bluenviron/gortsplib/v5/pkg/mikey"
	"github.com/bluenviron/gortsplib/v5/pkg/ntp"
	"github.com/bluenviron/gortsplib/v5/pkg/sdes"
)

const (
	masterKeyLength  = 16
	masterSaltLength = 14

	// KeyLength is the length of the master key and master salt.
	KeyLength = masterKeyLength + masterSaltLength

	// MKILength is the length of the master key indicator. Axis requires a 4-byte MKI.
	MKILength = 4
)

func randUint32() (uint32, error) {
	var b [4]byte
	_, err := rand.Read(b[:])
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b[:]), nil
}

func getMIKEYPayload[T mikey.Payload](mikeyMsg *mikey.Message) (T, bool) {
	var zero T
	for _, wrapped := range mikeyMsg.Payloads {
		if val, ok := wrapped.(T); ok {
			return val, true
		}
	}
	return zero, false
}

func mikeyGetSPPolicy(spPayload *mikey.PayloadSP, typ mikey.PayloadSPPolicyParamType) ([]byte, bool) {
	for _, pl := range spPayload.PolicyParams {
		if pl.Type == typ {
			return pl.Value, true
		}
	}
	return nil, false
}

// Context is a srtp.Context with
// - accessible key
// - accessible SSRCs
// - mutex around Encrypt*, ROC*.
type Context struct {
	Key       []byte
	MKI       []byte
	SSRCs     []uint32
	StartROCs []uint32

	w     *srtp.Context
	mutex sync.RWMutex
}

// Initialize initializes the context.
func (c *Context) Initialize() error {
	opts := make([]srtp.ContextOption, 0, 1)
	if len(c.MKI) != 0 {
		opts = append(opts, srtp.MasterKeyIndicator(c.MKI))
	}

	var err error
	c.w, err = srtp.CreateContext(c.Key[:16], c.Key[16:], srtp.ProtectionProfileAes128CmHmacSha1_80, opts...)
	if err != nil {
		return err
	}

	for i, roc := range c.StartROCs {
		c.w.SetROC(c.SSRCs[i], roc)
	}

	return nil
}

// DecryptRTP decrypts a RTP packet.
func (c *Context) DecryptRTP(dst []byte, encrypted []byte, header *rtp.Header) ([]byte, error) {
	return c.w.DecryptRTP(dst, encrypted, header)
}

// DecryptRTCP decrypts a RTCP packet.
func (c *Context) DecryptRTCP(dst []byte, encrypted []byte, header *rtcp.Header) ([]byte, error) {
	return c.w.DecryptRTCP(dst, encrypted, header)
}

// EncryptRTP encrypts a RTP packet.
func (c *Context) EncryptRTP(dst []byte, plaintext []byte, header *rtp.Header) ([]byte, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.w.EncryptRTP(dst, plaintext, header)
}

// EncryptRTCP encrypts a RTCP packet.
func (c *Context) EncryptRTCP(dst []byte, decrypted []byte, header *rtcp.Header) ([]byte, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.w.EncryptRTCP(dst, decrypted, header)
}

// ROC returns the current rollover counter of a SSRC.
func (c *Context) ROC(ssrc uint32) uint32 {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	v, _ := c.w.ROC(ssrc)
	return v
}

// FromMIKEY fills the Context with the content of a MIKEY message, and initializes it.
func (c *Context) FromMIKEY(mikeyMsg *mikey.Message) error {
	timePayload, ok := getMIKEYPayload[*mikey.PayloadT](mikeyMsg)
	if !ok {
		return fmt.Errorf("time payload not present")
	}

	ts := ntp.Decode(timePayload.TSValue)
	diff := time.Since(ts)
	if diff < -time.Hour || diff > time.Hour {
		return fmt.Errorf("NTP difference is too high")
	}

	spPayload, ok := getMIKEYPayload[*mikey.PayloadSP](mikeyMsg)
	if !ok {
		return fmt.Errorf("SP payload not present")
	}

	v, ok := mikeyGetSPPolicy(spPayload, mikey.PayloadSPPolicyParamTypeEncrAlg)
	if !ok || !bytes.Equal(v, []byte{1}) {
		return fmt.Errorf("missing or unsupported policy: PayloadSPPolicyParamTypeEncrAlg")
	}

	v, ok = mikeyGetSPPolicy(spPayload, mikey.PayloadSPPolicyParamTypeSessionEncrKeyLen)
	if !ok || !bytes.Equal(v, []byte{16}) {
		return fmt.Errorf("missing or unsupported policy: PayloadSPPolicyParamTypeSessionEncrKeyLen")
	}

	v, ok = mikeyGetSPPolicy(spPayload, mikey.PayloadSPPolicyParamTypeAuthAlg)
	if !ok || !bytes.Equal(v, []byte{1}) {
		return fmt.Errorf("missing or unsupported policy: PayloadSPPolicyParamTypeAuthAlg")
	}

	v, ok = mikeyGetSPPolicy(spPayload, mikey.PayloadSPPolicyParamTypeSRTPEncrOffOn)
	if !ok || !bytes.Equal(v, []byte{1}) {
		return fmt.Errorf("missing or unsupported policy: PayloadSPPolicyParamTypeSRTPEncrOffOn")
	}

	v, ok = mikeyGetSPPolicy(spPayload, mikey.PayloadSPPolicyParamTypeSRTCPEncrOffOn)
	if !ok || !bytes.Equal(v, []byte{1}) {
		return fmt.Errorf("missing or unsupported policy: PayloadSPPolicyParamTypeSRTCPEncrOffOn")
	}

	v, ok = mikeyGetSPPolicy(spPayload, mikey.PayloadSPPolicyParamTypeSRTPAuthOffOn)
	if !ok || !bytes.Equal(v, []byte{1}) {
		return fmt.Errorf("missing or unsupported policy: PayloadSPPolicyParamTypeSRTPAuthOffOn")
	}

	kemacPayload, ok := getMIKEYPayload[*mikey.PayloadKEMAC](mikeyMsg)
	if !ok {
		return fmt.Errorf("KEMAC payload not present")
	}

	if len(kemacPayload.SubPayloads) != 1 {
		return fmt.Errorf("multiple keys are present")
	}

	keyData := kemacPayload.SubPayloads[0]
	var key []byte

	// the master salt is either in a dedicated field or appended to the master key.
	if keyData.Type == mikey.SubPayloadKeyDataTypeTEKSalt {
		if len(keyData.KeyData) != masterKeyLength {
			return fmt.Errorf("unexpected key size: %d", len(keyData.KeyData))
		}

		if len(keyData.SaltData) != masterSaltLength {
			return fmt.Errorf("unexpected salt size: %d", len(keyData.SaltData))
		}

		key = slices.Concat(keyData.KeyData, keyData.SaltData)
	} else {
		if len(keyData.KeyData) != KeyLength {
			return fmt.Errorf("unexpected key size: %d", len(keyData.KeyData))
		}

		key = keyData.KeyData
	}

	ssrcs := make([]uint32, len(mikeyMsg.Header.CSIDMapInfo))
	startROCs := make([]uint32, len(mikeyMsg.Header.CSIDMapInfo))

	for i, entry := range mikeyMsg.Header.CSIDMapInfo {
		ssrcs[i] = entry.SSRC
		startROCs[i] = entry.ROC
	}

	c.Key = key
	c.MKI = keyData.SPI
	c.SSRCs = ssrcs
	c.StartROCs = startROCs

	return c.Initialize()
}

// ToMIKEY converts the Context into a MIKEY message.
func (c *Context) ToMIKEY() (*mikey.Message, error) {
	csbID, err := randUint32()
	if err != nil {
		return nil, err
	}

	msg := &mikey.Message{
		Header: mikey.Header{
			Version: 1,
			CSBID:   csbID,
		},
	}

	msg.Header.CSIDMapInfo = make([]mikey.SRTPIDEntry, len(c.SSRCs))

	n := 0
	for _, ssrc := range c.SSRCs {
		msg.Header.CSIDMapInfo[n] = mikey.SRTPIDEntry{
			PolicyNo: 0,
			SSRC:     ssrc,
			ROC:      c.ROC(ssrc),
		}
		n++
	}

	randData := make([]byte, 16)
	_, err = rand.Read(randData)
	if err != nil {
		return nil, err
	}

	profile := srtp.ProtectionProfileAes128CmHmacSha1_80

	keyLen, err := profile.KeyLen()
	if err != nil {
		return nil, err
	}

	authKeyLen, err := profile.AuthKeyLen()
	if err != nil {
		return nil, err
	}

	authTagLen, err := profile.AuthTagRTPLen()
	if err != nil {
		return nil, err
	}

	var kv mikey.SubPayloadKeyDataKV
	if len(c.MKI) != 0 {
		kv = mikey.SubPayloadKeyDataKVSPI
	} else {
		kv = mikey.SubPayloadKeyDataKVNull
	}

	msg.Payloads = []mikey.Payload{
		&mikey.PayloadT{
			TSType:  0,
			TSValue: ntp.Encode(time.Now()),
		},
		&mikey.PayloadRAND{
			Data: randData,
		},
		&mikey.PayloadSP{
			PolicyParams: []mikey.PayloadSPPolicyParam{
				{
					Type:  mikey.PayloadSPPolicyParamTypeEncrAlg,
					Value: []byte{1},
				},
				{
					Type:  mikey.PayloadSPPolicyParamTypeSessionEncrKeyLen,
					Value: []byte{byte(keyLen)},
				},
				{
					Type:  mikey.PayloadSPPolicyParamTypeAuthAlg,
					Value: []byte{1},
				},
				{
					Type:  mikey.PayloadSPPolicyParamTypeSessionAuthKeyLen,
					Value: []byte{byte(authKeyLen)},
				},
				{
					Type:  mikey.PayloadSPPolicyParamTypeSRTPEncrOffOn,
					Value: []byte{1},
				},
				{
					Type:  mikey.PayloadSPPolicyParamTypeSRTCPEncrOffOn,
					Value: []byte{1},
				},
				{
					Type:  mikey.PayloadSPPolicyParamTypeSRTPAuthOffOn,
					Value: []byte{1},
				},
				{
					Type:  mikey.PayloadSPPolicyParamTypeAuthTagLen,
					Value: []byte{byte(authTagLen)},
				},
			},
		},
		&mikey.PayloadKEMAC{
			SubPayloads: []*mikey.SubPayloadKeyData{
				{
					Type:    mikey.SubPayloadKeyDataTypeTEK,
					KV:      kv,
					KeyData: c.Key,
					SPI:     c.MKI,
				},
			},
		},
	}

	return msg, nil
}

// FromSDES fills the Context with the content of a SDES (RFC 4568) "a=crypto" attribute,
// as parsed by pkg/sdes, and initializes it. Unlike FromMIKEY, SDES
// carries no per-SSRC starting ROC or MKI in-band, so those are left at
// their zero values, which is correct since we're attaching to a stream fresh
// at SETUP time.
func (c *Context) FromSDES(sd *sdes.SDES) error {
	if sd.Suite != "AES_CM_128_HMAC_SHA1_80" {
		return fmt.Errorf("unsupported SDES crypto suite: %v", sd.Suite)
	}

	if len(sd.Key) != KeyLength {
		return fmt.Errorf("unexpected SDES key size: %d", len(sd.Key))
	}

	c.Key = sd.Key

	return c.Initialize()
}
