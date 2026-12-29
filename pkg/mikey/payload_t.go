package mikey

import (
	"encoding/binary"
	"fmt"
)

// PayloadT is a timestamp payload.
type PayloadT struct {
	TSType  uint8
	TSValue uint64
}

func (p *PayloadT) unmarshal(buf []byte) (int, error) {
	if len(buf) < 10 {
		return 0, fmt.Errorf("buffer too short")
	}

	n := 1
	p.TSType = buf[n]
	n++

	if p.TSType != 0 {
		return 0, fmt.Errorf("unsupported TSType: %v", p.TSType)
	}

	p.TSValue = binary.BigEndian.Uint64(buf[n:])
	n += 8

	return n, nil
}

func (PayloadT) typ() payloadType {
	return payloadTypeT
}

func (p PayloadT) marshalSize() int {
	return 10
}

func (p PayloadT) marshalTo(buf []byte) (int, error) {
	buf[1] = p.TSType
	binary.BigEndian.PutUint64(buf[2:], p.TSValue)
	return 10, nil
}
