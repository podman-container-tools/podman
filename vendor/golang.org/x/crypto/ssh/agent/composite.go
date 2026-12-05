// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package agent

import (
	"bytes"
	"errors"

	"golang.org/x/crypto/ssh"
)

type compositeKeyMsg struct {
	Type        string `sshtype:"17|25"`
	Pub         []byte
	Priv        []byte
	Comments    string
	Constraints []byte `ssh:"rest"`
}

type compositeCertMsg struct {
	Type        string `sshtype:"17|25"`
	CertBytes   []byte
	Priv        []byte
	Comments    string
	Constraints []byte `ssh:"rest"`
}

// compositePublicKey returns the encoding of the public key of k. It fails if
// k is not a valid key.
func compositePublicKey(k *ssh.CompositePrivateKey) ([]byte, error) {
	if k == nil {
		return nil, errors.New("agent: invalid composite key")
	}
	pub, err := ssh.NewPublicKey(k.Public())
	if err != nil {
		return nil, err
	}
	var w struct {
		Name     string
		KeyBytes []byte
	}
	if err := ssh.Unmarshal(pub.Marshal(), &w); err != nil {
		return nil, err
	}
	return w.KeyBytes, nil
}

func marshalCompositeKey(k *ssh.CompositePrivateKey, comment string, constraints []byte) ([]byte, error) {
	pub, err := compositePublicKey(k)
	if err != nil {
		return nil, err
	}
	return ssh.Marshal(compositeKeyMsg{
		Type:        k.Algorithm(),
		Pub:         pub,
		Priv:        k.Bytes(),
		Comments:    comment,
		Constraints: constraints,
	}), nil
}

func marshalCompositeCert(k *ssh.CompositePrivateKey, cert *ssh.Certificate, comment string, constraints []byte) ([]byte, error) {
	if _, err := compositePublicKey(k); err != nil {
		return nil, err
	}
	return ssh.Marshal(compositeCertMsg{
		Type:        cert.Type(),
		CertBytes:   cert.Marshal(),
		Priv:        k.Bytes(),
		Comments:    comment,
		Constraints: constraints,
	}), nil
}

func parseCompositeKey(req []byte) (*AddedKey, error) {
	var k compositeKeyMsg
	if err := ssh.Unmarshal(req, &k); err != nil {
		return nil, err
	}
	priv, err := ssh.NewCompositePrivateKey(k.Type, k.Priv)
	if err != nil {
		return nil, err
	}
	pub, err := compositePublicKey(priv)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(pub, k.Pub) {
		return nil, errors.New("agent: public key does not match private key")
	}

	addedKey := &AddedKey{PrivateKey: priv, Comment: k.Comments}
	if err := setConstraints(addedKey, k.Constraints); err != nil {
		return nil, err
	}
	return addedKey, nil
}

func parseCompositeCert(req []byte) (*AddedKey, error) {
	var k compositeCertMsg
	if err := ssh.Unmarshal(req, &k); err != nil {
		return nil, err
	}
	pubKey, err := ssh.ParsePublicKey(k.CertBytes)
	if err != nil {
		return nil, err
	}
	cert, ok := pubKey.(*ssh.Certificate)
	if !ok {
		return nil, errors.New("agent: bad composite certificate")
	}
	if cert.Type() != k.Type {
		return nil, errors.New("agent: certificate type does not match the key type")
	}
	priv, err := ssh.NewCompositePrivateKey(cert.Key.Type(), k.Priv)
	if err != nil {
		return nil, err
	}
	pub, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(pub.Marshal(), cert.Key.Marshal()) {
		return nil, errors.New("agent: certificate does not match private key")
	}

	addedKey := &AddedKey{PrivateKey: priv, Certificate: cert, Comment: k.Comments}
	if err := setConstraints(addedKey, k.Constraints); err != nil {
		return nil, err
	}
	return addedKey, nil
}
