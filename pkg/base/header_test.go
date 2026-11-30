package base_test

import (
	"bufio"
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/base"
)

const optionsRequestLine = "OPTIONS * RTSP/1.0\r\n"

var casesHeader = []struct {
	name   string
	dec    []byte
	enc    []byte
	header base.Header
}{
	{
		"single",
		[]byte("Proxy-Require: gzipped-messages\r\n" +
			"Require: implicit-play\r\n" +
			"\r\n"),
		[]byte("Proxy-Require: gzipped-messages\r\n" +
			"Require: implicit-play\r\n" +
			"\r\n"),
		base.Header{
			"Require":       {"implicit-play"},
			"Proxy-Require": {"gzipped-messages"},
		},
	},
	{
		"multiple",
		[]byte("WWW-Authenticate: Digest realm=\"4419b63f5e51\", " +
			"nonce=\"8b84a3b789283a8bea8da7fa7d41f08b\", stale=\"FALSE\"\r\n" +
			"WWW-Authenticate: Basic realm=\"4419b63f5e51\"\r\n" +
			"\r\n"),
		[]byte("WWW-Authenticate: Digest realm=\"4419b63f5e51\", " +
			"nonce=\"8b84a3b789283a8bea8da7fa7d41f08b\", stale=\"FALSE\"\r\n" +
			"WWW-Authenticate: Basic realm=\"4419b63f5e51\"\r\n" +
			"\r\n"),
		base.Header{
			"WWW-Authenticate": {
				`Digest realm="4419b63f5e51", nonce="8b84a3b789283a8bea8da7fa7d41f08b", stale="FALSE"`,
				`Basic realm="4419b63f5e51"`,
			},
		},
	},
	{
		"empty",
		[]byte("Testing:\r\n" +
			"\r\n"),
		[]byte("Testing: \r\n" +
			"\r\n"),
		base.Header{
			"Testing": {""},
		},
	},
	{
		"without space",
		[]byte("CSeq:2\r\n" +
			"\r\n"),
		[]byte("CSeq: 2\r\n" +
			"\r\n"),
		base.Header{
			"CSeq": {"2"},
		},
	},
	{
		"with multiple spaces",
		[]byte("CSeq:  2\r\n" +
			"\r\n"),
		[]byte("CSeq: 2\r\n" +
			"\r\n"),
		base.Header{
			"CSeq": {"2"},
		},
	},
	{
		"normalized keys, standard",
		[]byte("content-type: testing\r\n" +
			"content-length: 0\r\n" +
			"\r\n"),
		[]byte("Content-Length: 0\r\n" +
			"Content-Type: testing\r\n" +
			"\r\n"),
		base.Header{
			"Content-Length": {"0"},
			"Content-Type":   {"testing"},
		},
	},
	{
		"normalized keys, non-standard",
		[]byte("www-authenticate: value\r\n" +
			"cseq: value\r\n" +
			"rtp-info: value\r\n" +
			"keymgmt: value\r\n" +
			"\r\n"),
		[]byte("CSeq: value\r\n" +
			"KeyMgmt: value\r\n" +
			"RTP-Info: value\r\n" +
			"WWW-Authenticate: value\r\n" +
			"\r\n"),
		base.Header{
			"CSeq":             {"value"},
			"RTP-Info":         {"value"},
			"WWW-Authenticate": {"value"},
			"KeyMgmt":          {"value"},
		},
	},
}

func TestHeaderUnmarshal(t *testing.T) {
	for _, ca := range casesHeader {
		t.Run(ca.name, func(t *testing.T) {
			wire := append([]byte(optionsRequestLine), ca.dec...)
			var req base.Request
			err := req.Unmarshal(bufio.NewReader(bytes.NewReader(wire)))
			require.NoError(t, err)
			require.Equal(t, ca.header, req.Header)
		})
	}
}

func TestHeaderMarshal(t *testing.T) {
	for _, ca := range casesHeader {
		t.Run(ca.name, func(t *testing.T) {
			req := base.Request{Method: base.Options, Header: ca.header}
			wire, err := req.Marshal()
			require.NoError(t, err)
			require.Equal(t, append([]byte(optionsRequestLine), ca.enc...), wire)
		})
	}
}
