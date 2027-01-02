package description

import (
	"encoding/base64"
	"fmt"
	"net/netip"
	"strings"

	"github.com/pion/sdp/v3"

	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/mikey"
	gosdp "github.com/bluenviron/gortsplib/v5/pkg/sdp"
)

func atLeastOneHasMID(medias []*Media) bool {
	for _, media := range medias {
		if media.ID != "" {
			return true
		}
	}
	return false
}

func atLeastOneDoesNotHaveMID(medias []*Media) bool {
	for _, media := range medias {
		if media.ID == "" {
			return true
		}
	}
	return false
}

func atLeastOneIsNotBackChannel(medias []*Media) bool {
	for _, media := range medias {
		if !media.IsBackChannel {
			return true
		}
	}
	return false
}

func atLeastOneIsBackChannel(medias []*Media) bool {
	for _, media := range medias {
		if media.IsBackChannel {
			return true
		}
	}
	return false
}

func hasMediaWithID(medias []*Media, id string) bool {
	for _, media := range medias {
		if media.ID == id {
			return true
		}
	}
	return false
}

// SessionFECGroup is a FEC group.
type SessionFECGroup []string

// Session is the description of a RTSP stream.
type Session struct {
	// Base URL of the stream (read only).
	BaseURL *base.URL

	// Title of the stream (optional).
	Title string

	// Whether to advertise 224.1.0.0 as the multicast address in SDP.
	//
	// Deprecated: use MulticastIP instead.
	Multicast bool

	// Optional multicast address to advertise in SDP.
	MulticastIP netip.Addr

	// key-mgmt attribute.
	KeyMgmtMikey *mikey.Message

	// FEC groups (RFC5109).
	FECGroups []SessionFECGroup

	// Media streams.
	Medias []*Media
}

// FindFormat finds a certain format among all the formats in all the medias of the stream.
// If the format is found, it is inserted into forma, and its media is returned.
func (d *Session) FindFormat(forma any) *Media {
	for _, media := range d.Medias {
		ok := media.FindFormat(forma)
		if ok {
			return media
		}
	}
	return nil
}

// Unmarshal decodes the description from SDP.
//
// Deprecated: use Unmarshal2.
func (d *Session) Unmarshal(ssd *gosdp.SessionDescription) error {
	return d.Unmarshal2((*sdp.SessionDescription)(ssd))
}

// Unmarshal2 decodes the description from SDP.
func (d *Session) Unmarshal2(ssd *sdp.SessionDescription) error {
	d.Title = string(ssd.SessionName)
	if d.Title == " " {
		d.Title = ""
	}

	if enc := getAttribute(ssd.Attributes, "key-mgmt"); enc != "" {
		if !strings.HasPrefix(enc, "mikey ") {
			return fmt.Errorf("unsupported key-mgmt: %v", enc)
		}

		enc2, err := base64.StdEncoding.DecodeString(enc[len("mikey "):])
		if err != nil {
			return err
		}

		d.KeyMgmtMikey = &mikey.Message{}
		err = d.KeyMgmtMikey.Unmarshal(enc2)
		if err != nil {
			return err
		}
	}

	if len(ssd.MediaDescriptions) == 0 {
		return fmt.Errorf("no media streams are present in SDP")
	}

	d.Medias = make([]*Media, 0, len(ssd.MediaDescriptions))
	var firstMediaErr error

	for i, md := range ssd.MediaDescriptions {
		var m Media
		err := m.Unmarshal(md)
		if err != nil {
			if firstMediaErr == nil {
				firstMediaErr = fmt.Errorf("media %d is invalid: %w", i+1, err)
			}
			continue
		}

		if m.ID != "" && hasMediaWithID(d.Medias, m.ID) {
			return fmt.Errorf("duplicate media IDs")
		}

		d.Medias = append(d.Medias, &m)
	}

	if len(d.Medias) == 0 {
		return firstMediaErr
	}

	if atLeastOneHasMID(d.Medias) && atLeastOneDoesNotHaveMID(d.Medias) {
		return fmt.Errorf("media IDs sent partially")
	}

	// Some cameras mark medias as back channels even though they are not.
	// Try to detect this by checking whether in the full SDP there are both
	// back channels and standard channels, unmarking back channels otherwise.
	if !atLeastOneIsNotBackChannel(d.Medias) {
		for _, m := range d.Medias {
			m.IsBackChannel = false
		}
	}

	for _, attr := range ssd.Attributes {
		if attr.Key == "group" && strings.HasPrefix(attr.Value, "FEC ") {
			group := SessionFECGroup(strings.Split(attr.Value[len("FEC "):], " "))

			for _, id := range group {
				if !hasMediaWithID(d.Medias, id) {
					return fmt.Errorf("FEC group points to an invalid media ID: %v", id)
				}
			}

			d.FECGroups = append(d.FECGroups, group)
		}
	}

	return nil
}

// Marshal encodes the description in SDP format.
func (d Session) Marshal() ([]byte, error) {
	var sessionName sdp.SessionName
	if d.Title != "" {
		sessionName = sdp.SessionName(d.Title)
	} else {
		// RFC 4566: If a session has no meaningful name, the
		// value "s= " SHOULD be used (i.e., a single space as the session name).
		sessionName = sdp.SessionName(" ")
	}

	address := "0.0.0.0"
	addressType := "IP4"

	if d.Multicast {
		address = "224.1.0.0"
	} else if d.MulticastIP.IsValid() {
		ip := d.MulticastIP.Unmap()
		address = ip.String()
		if ip.Is6() {
			addressType = "IP6"
		}
	}

	sout := &sdp.SessionDescription{
		SessionName: sessionName,
		Origin: sdp.Origin{
			Username:       "-",
			NetworkType:    "IN",
			AddressType:    "IP4",
			UnicastAddress: "127.0.0.1",
		},
		// required by Darwin Streaming Server
		ConnectionInformation: &sdp.ConnectionInformation{
			NetworkType: "IN",
			AddressType: addressType,
			Address:     &sdp.Address{Address: address},
		},
		TimeDescriptions: []sdp.TimeDescription{
			{Timing: sdp.Timing{StartTime: 0, StopTime: 0}},
		},
	}

	for _, group := range d.FECGroups {
		sout.Attributes = append(sout.Attributes, sdp.Attribute{
			Key:   "group",
			Value: "FEC " + strings.Join(group, " "),
		})
	}

	if d.KeyMgmtMikey != nil {
		keyEnc, err := d.KeyMgmtMikey.Marshal()
		if err != nil {
			return nil, err
		}

		sout.Attributes = append(sout.Attributes, sdp.Attribute{
			Key:   "key-mgmt",
			Value: "mikey " + base64.StdEncoding.EncodeToString(keyEnc),
		})
	}

	sout.MediaDescriptions = make([]*sdp.MediaDescription, len(d.Medias))
	atLeastOneIsBackChannel := atLeastOneIsBackChannel(d.Medias)

	for i, media := range d.Medias {
		med, err := media.Marshal()
		if err != nil {
			return nil, err
		}

		if !media.IsBackChannel && atLeastOneIsBackChannel {
			med.Attributes = append(med.Attributes, sdp.Attribute{
				Key: "recvonly",
			})
		}

		sout.MediaDescriptions[i] = med
	}

	out, _ := sout.Marshal()

	return out, nil
}
