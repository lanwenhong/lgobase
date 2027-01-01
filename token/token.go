package token

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
)

const (
	TOKEN_HEADER_MAGIC = uint32(0xEF3F2F30)
	// TOKEN_VERSION is the current protocol version byte (Token.Ver low 8 bits).
	// Version 0 is accepted for historical tokens.
	TOKEN_VERSION = uint8(1)
)

// Token retains the historical field names and JSON tags.
type Token struct {
	//header
	Magic  uint32 `json:"-"`
	Ver    uint32 `json:"-"` //第32bit位标记（uid64或32）第31bit位标记（deadline 64或32） 第25bit-第30bit（idc标记）2byte-3byte(随机数）1byte（version）
	Mac    uint64 `json:"-"` //8字节校验mac
	Idc    uint8  `json:"-"` //idc机房标记， 最高支持0-31
	FlagUC string `json:"-"` //1byte区分存储的是uid还是customer_id

	//body
	Uid       uint64 `json:"userid,omitempty"`   //8字节Uid
	OpUid     uint16 `json:"opuid,omitempty"`    //2字节opuid
	Expire    uint32 `json:"__expi__,omitempty"` //4byte过期时间
	Deadline  uint64 `json:"-"`                  //过期时间戳
	Udid      string `json:"udid,omitempty"`     //21byte
	Tkey      string `json:"-"`                  //机密key
	Del       int    `json:"__del__,omitempty"`
	CustomeId uint64 `json:"customer_id,omitempty"`
}

func (tk *Token) PackReplace(ctx context.Context, src string) string {
	b := []byte(src)
	n := 0
	for i := range b {
		switch b[i] {
		case '+':
			b[i] = '-'
		case '/':
			b[i] = '_'
		case '=':
			b[i] = 0x00
			n++
		}
	}
	return string(b[:len(b)-n])
}

func (k *Token) UnpackReplace(ctx context.Context, src string) string {
	b := []byte(src)
	for i := range b {
		switch b[i] {
		case '-':
			b[i] = '+'
		case '_':
			b[i] = '/'
		}
	}
	if len(b)%4 != 0 {
		padding := 4 - len(b)%4
		for i := 0; i < padding; i++ {
			b = append(b, "="...)
		}
	}
	return string(b)
}

var errInvalid = errors.New("token: invalid token")
var errKey = errors.New("token: key must be 32 bytes")

func validateTokenVersion(version uint32) error {
	ver := uint8(version)
	if ver != 0 && ver != TOKEN_VERSION {
		return errInvalid
	}
	return nil
}

// Pack serializes the existing wire format. Tkey is supplied by the caller.
func (tk *Token) Pack(ctx context.Context) (string, error) {
	if len(tk.Tkey) != 32 {
		return "", errKey
	}
	if len(tk.FlagUC) != 1 {
		return "", errors.New("token: FlagUC must be one byte")
	}
	var random [2]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	raw, err := tk.nativePack(binary.LittleEndian.Uint16(random[:]))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (tk *Token) UnPack(ctx context.Context, text string) error {
	return tk.decode(ctx, text, false)
}

func (tk *Token) UnPackOld(ctx context.Context, text string) error {
	return tk.decode(ctx, text, true)
}

func (tk *Token) decode(ctx context.Context, text string, legacy bool) error {
	if len(tk.Tkey) != 32 {
		return errKey
	}
	if len(text) == 0 || len(text) > 256 {
		return errInvalid
	}
	raw, err := base64.StdEncoding.DecodeString(tk.UnpackReplace(ctx, text))
	if err != nil || len(raw) < 4 {
		return errInvalid
	}
	magic := binary.LittleEndian.Uint32(raw)
	useOld := legacy || magic != TOKEN_HEADER_MAGIC
	next := *tk
	if err := next.nativeUnpack(raw, useOld); err != nil {
		return err
	}
	if err := validateTokenVersion(next.Ver); err != nil {
		return err
	}
	if !legacy {
		next.Magic = magic
	}
	*tk = next
	return nil
}

// TkMac is kept solely for compatibility with existing callers.
func (tk *Token) TkMac(ctx context.Context, data, key, iv []byte) ([]byte, error) {
	if len(data) != 8 && (len(key) != 32 || len(iv) != 16) {
		return nil, errInvalid
	}
	return nativeMAC(data, key, iv)
}
