package srtpcontext_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/internal/srtpcontext"
	"github.com/bluenviron/gortsplib/v5/pkg/mikey"
	"github.com/bluenviron/gortsplib/v5/pkg/ntp"
	"github.com/bluenviron/gortsplib/v5/pkg/sdes"
)

var testKey = []byte{
	0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f,
	0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d,
}

var testMKI = []byte{0xaa, 0xbb, 0xcc, 0xdd}

func mustMarshalRTP(t *testing.T, ssrc uint32) []byte {
	t.Helper()

	buf, err := (&rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			PayloadType:    96,
			SequenceNumber: 1234,
			Timestamp:      5678,
			SSRC:           ssrc,
		},
		Payload: []byte{1, 2, 3, 4},
	}).Marshal()
	require.NoError(t, err)
	return buf
}

func mustMarshalRTCP(t *testing.T, ssrc uint32) []byte {
	t.Helper()

	buf, err := (&rtcp.SenderReport{
		SSRC:        ssrc,
		NTPTime:     1,
		RTPTime:     2,
		PacketCount: 3,
		OctetCount:  4,
	}).Marshal()
	require.NoError(t, err)
	return buf
}

func newContext(t *testing.T, mki []byte) *srtpcontext.Context {
	t.Helper()

	c := &srtpcontext.Context{
		Key:       testKey,
		MKI:       mki,
		SSRCs:     []uint32{1, 2},
		StartROCs: []uint32{3, 4},
	}
	err := c.Initialize()
	require.NoError(t, err)
	return c
}

func requireSameStream(t *testing.T, enc *srtpcontext.Context, dec *srtpcontext.Context) {
	t.Helper()

	plainRTP := mustMarshalRTP(t, 1)
	encrypted, err := enc.EncryptRTP(nil, plainRTP, nil)
	require.NoError(t, err)
	require.NotEqual(t, plainRTP, encrypted)
	decrypted, err := dec.DecryptRTP(nil, encrypted, nil)
	require.NoError(t, err)
	require.Equal(t, plainRTP, decrypted)

	plainRTCP := mustMarshalRTCP(t, 1)
	encrypted, err = enc.EncryptRTCP(nil, plainRTCP, nil)
	require.NoError(t, err)
	require.NotEqual(t, plainRTCP, encrypted)
	decrypted, err = dec.DecryptRTCP(nil, encrypted, nil)
	require.NoError(t, err)
	require.Equal(t, plainRTCP, decrypted)
}

func validMikey(t *testing.T) *mikey.Message {
	t.Helper()

	msg, err := newContext(t, nil).ToMIKEY()
	require.NoError(t, err)
	return msg
}

func TestContextEncryptDecrypt(t *testing.T) {
	for _, ca := range []struct {
		name string
		mki  []byte
	}{
		{"without mki", nil},
		{"with mki", testMKI},
	} {
		t.Run(ca.name, func(t *testing.T) {
			enc := &srtpcontext.Context{Key: testKey, MKI: ca.mki}
			require.NoError(t, enc.Initialize())

			dec := &srtpcontext.Context{Key: testKey, MKI: ca.mki}
			require.NoError(t, dec.Initialize())

			requireSameStream(t, enc, dec)
		})
	}
}

func TestContextDecryptWithWrongKey(t *testing.T) {
	enc := &srtpcontext.Context{Key: testKey}
	require.NoError(t, enc.Initialize())

	wrongKey := append([]byte(nil), testKey...)
	wrongKey[0] ^= 0xff
	dec := &srtpcontext.Context{Key: wrongKey}
	require.NoError(t, dec.Initialize())

	encrypted, err := enc.EncryptRTP(nil, mustMarshalRTP(t, 1), nil)
	require.NoError(t, err)

	_, err = dec.DecryptRTP(nil, encrypted, nil)
	require.Error(t, err)
}

func TestContextInitializeError(t *testing.T) {
	c := &srtpcontext.Context{Key: testKey[:16]}
	require.Error(t, c.Initialize())
}

func TestContextROC(t *testing.T) {
	c := newContext(t, nil)
	require.Equal(t, uint32(3), c.ROC(1))
	require.Equal(t, uint32(4), c.ROC(2))
	require.Equal(t, uint32(0), c.ROC(3))
}

func TestMIKEYRoundtrip(t *testing.T) {
	for _, ca := range []struct {
		name string
		mki  []byte
	}{
		{"without mki", nil},
		{"with mki", testMKI},
	} {
		t.Run(ca.name, func(t *testing.T) {
			c1 := newContext(t, ca.mki)

			msg, err := c1.ToMIKEY()
			require.NoError(t, err)

			buf, err := msg.Marshal()
			require.NoError(t, err)

			var msg2 mikey.Message
			err = msg2.Unmarshal(buf)
			require.NoError(t, err)

			c2 := &srtpcontext.Context{}
			err = c2.FromMIKEY(&msg2)
			require.NoError(t, err)

			require.Equal(t, c1.Key, c2.Key)
			require.Equal(t, c1.MKI, c2.MKI)
			require.Equal(t, c1.SSRCs, c2.SSRCs)
			require.Equal(t, c1.StartROCs, c2.StartROCs)

			requireSameStream(t, c1, c2)
		})
	}
}

func TestFromMIKEYSalt(t *testing.T) {
	for _, ca := range []struct {
		name string
		mki  []byte
	}{
		{"without mki", nil},
		{"with mki", testMKI},
	} {
		t.Run(ca.name, func(t *testing.T) {
			c1 := newContext(t, ca.mki)

			msg, err := c1.ToMIKEY()
			require.NoError(t, err)

			// move the salt from the key to its own field.
			for _, pl := range msg.Payloads {
				if kemac, ok := pl.(*mikey.PayloadKEMAC); ok {
					kemac.SubPayloads[0].Type = mikey.SubPayloadKeyDataTypeTEKSalt
					kemac.SubPayloads[0].KeyData = testKey[:16]
					kemac.SubPayloads[0].SaltData = testKey[16:]
				}
			}

			buf, err := msg.Marshal()
			require.NoError(t, err)

			var msg2 mikey.Message
			err = msg2.Unmarshal(buf)
			require.NoError(t, err)

			c2 := &srtpcontext.Context{}
			err = c2.FromMIKEY(&msg2)
			require.NoError(t, err)

			require.Equal(t, c1.Key, c2.Key)
			require.Equal(t, c1.MKI, c2.MKI)

			requireSameStream(t, c1, c2)
		})
	}
}

func TestFromMIKEYSaltErrors(t *testing.T) {
	for _, ca := range []struct {
		name     string
		keyData  []byte
		saltData []byte
		err      string
	}{
		{"invalid key size", testKey[:14], testKey[14:], "unexpected key size: 14"},
		{"invalid salt size", testKey[:16], testKey[16:28], "unexpected salt size: 12"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			msg, err := newContext(t, nil).ToMIKEY()
			require.NoError(t, err)

			for _, pl := range msg.Payloads {
				if kemac, ok := pl.(*mikey.PayloadKEMAC); ok {
					kemac.SubPayloads[0].Type = mikey.SubPayloadKeyDataTypeTEKSalt
					kemac.SubPayloads[0].KeyData = ca.keyData
					kemac.SubPayloads[0].SaltData = ca.saltData
				}
			}

			c := &srtpcontext.Context{}
			err = c.FromMIKEY(msg)
			require.EqualError(t, err, ca.err)
		})
	}
}

func TestToMIKEYCurrentROC(t *testing.T) {
	c := &srtpcontext.Context{Key: testKey, SSRCs: []uint32{1}}
	require.NoError(t, c.Initialize())

	for i := range 3 {
		buf, err := (&rtp.Packet{
			Header: rtp.Header{
				Version:        2,
				SequenceNumber: uint16(65535 - i),
				SSRC:           1,
			},
		}).Marshal()
		require.NoError(t, err)

		_, err = c.EncryptRTP(nil, buf, nil)
		require.NoError(t, err)
	}

	msg, err := c.ToMIKEY()
	require.NoError(t, err)
	require.Equal(t, []mikey.SRTPIDEntry{{SSRC: 1, ROC: c.ROC(1)}}, msg.Header.CSIDMapInfo)
}

func TestFromMIKEYErrors(t *testing.T) {
	removePayload := func(msg *mikey.Message, typ mikey.Payload) {
		for i, pl := range msg.Payloads {
			if reflect.TypeOf(pl) == reflect.TypeOf(typ) {
				msg.Payloads = append(msg.Payloads[:i], msg.Payloads[i+1:]...)
				return
			}
		}
		t.Fatal("payload not found")
	}

	for _, ca := range []struct {
		name   string
		mutate func(*mikey.Message)
		err    string
	}{
		{
			"missing time",
			func(msg *mikey.Message) { removePayload(msg, &mikey.PayloadT{}) },
			"time payload not present",
		},
		{
			"time too far in the past",
			func(msg *mikey.Message) {
				msg.Payloads[0].(*mikey.PayloadT).TSValue = ntp.Encode(time.Now().Add(-2 * time.Hour))
			},
			"NTP difference is too high",
		},
		{
			"time too far in the future",
			func(msg *mikey.Message) {
				msg.Payloads[0].(*mikey.PayloadT).TSValue = ntp.Encode(time.Now().Add(2 * time.Hour))
			},
			"NTP difference is too high",
		},
		{
			"missing SP",
			func(msg *mikey.Message) { removePayload(msg, &mikey.PayloadSP{}) },
			"SP payload not present",
		},
		{
			"unsupported policy",
			func(msg *mikey.Message) {
				for _, pl := range msg.Payloads {
					if sp, ok := pl.(*mikey.PayloadSP); ok {
						sp.PolicyParams[0].Value = []byte{99}
					}
				}
			},
			"missing or unsupported policy",
		},
		{
			"missing policy",
			func(msg *mikey.Message) {
				for _, pl := range msg.Payloads {
					if sp, ok := pl.(*mikey.PayloadSP); ok {
						sp.PolicyParams = nil
					}
				}
			},
			"missing or unsupported policy",
		},
		{
			"missing KEMAC",
			func(msg *mikey.Message) { removePayload(msg, &mikey.PayloadKEMAC{}) },
			"KEMAC payload not present",
		},
		{
			"multiple keys",
			func(msg *mikey.Message) {
				for _, pl := range msg.Payloads {
					if kemac, ok := pl.(*mikey.PayloadKEMAC); ok {
						kemac.SubPayloads = append(kemac.SubPayloads, kemac.SubPayloads[0])
					}
				}
			},
			"multiple keys are present",
		},
		{
			"wrong key size",
			func(msg *mikey.Message) {
				for _, pl := range msg.Payloads {
					if kemac, ok := pl.(*mikey.PayloadKEMAC); ok {
						kemac.SubPayloads[0].KeyData = kemac.SubPayloads[0].KeyData[:29]
					}
				}
			},
			"unexpected key size: 29",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			msg := validMikey(t)
			ca.mutate(msg)

			err := (&srtpcontext.Context{}).FromMIKEY(msg)
			require.ErrorContains(t, err, ca.err)
		})
	}
}

func TestFromSDES(t *testing.T) {
	c1 := &srtpcontext.Context{}
	err := c1.FromSDES(&sdes.SDES{
		Tag:   1,
		Suite: "AES_CM_128_HMAC_SHA1_80",
		Key:   testKey,
	})
	require.NoError(t, err)

	require.Equal(t, testKey, c1.Key)
	require.Empty(t, c1.MKI)
	require.Empty(t, c1.SSRCs)

	c2 := &srtpcontext.Context{Key: testKey}
	require.NoError(t, c2.Initialize())

	requireSameStream(t, c2, c1)
}

func TestFromSDESErrors(t *testing.T) {
	for _, ca := range []struct {
		name string
		sd   sdes.SDES
		err  string
	}{
		{
			"unsupported suite",
			sdes.SDES{Suite: "AES_CM_128_HMAC_SHA1_32", Key: testKey},
			"unsupported SDES crypto suite: AES_CM_128_HMAC_SHA1_32",
		},
		{
			"wrong key size",
			sdes.SDES{Suite: "AES_CM_128_HMAC_SHA1_80", Key: testKey[:29]},
			"unexpected SDES key size: 29",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			err := (&srtpcontext.Context{}).FromSDES(&ca.sd)
			require.EqualError(t, err, ca.err)
		})
	}
}
