// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

// Command packfeed stages independently signed adaptive packages for NoyaBox.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/stellasora-cafe/noyabox/internal/packfeed"
	"github.com/stellasora-cafe/noyabox/internal/publisher"
)

type options struct {
	region, game, client string
	revision             int
	input, out, previous string
	manifestOnly         bool
}

func main() {
	var opt options
	initOnly := flag.Bool("init-key", false, "初始化基础包发布密钥并输出公钥")
	flag.StringVar(&opt.region, "region", "", "CN（含 B 服）或 JP")
	flag.StringVar(&opt.game, "game", "", "计划中的游戏版本")
	flag.StringVar(&opt.client, "client", "", "计划中的客户端版本")
	flag.IntVar(&opt.revision, "revision", 0, "此组版本的基础包修订号，从 1 开始")
	flag.StringVar(&opt.previous, "previous", "", "修订号大于 1 时提供上一版签名清单")
	flag.StringVar(&opt.input, "input", "", "包含 resources.pack 和 runtime.pack 的目录")
	flag.StringVar(&opt.out, "out", "", "新建本地输出目录")
	flag.BoolVar(&opt.manifestOnly, "manifest-only", false, "仅输出签名清单，跳过分片和离线 ZIP")
	flag.Parse()
	if flag.NArg() != 0 || (*initOnly && flag.NFlag() != 1) || (!*initOnly && flag.NFlag() == 0) {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*initOnly, opt, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(initOnly bool, opt options, stdout io.Writer) error {
	path, err := publisher.KeyPath(publisher.Adaptive)
	if err != nil {
		return err
	}
	if initOnly {
		pub, err := publisher.InitKey(path)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, base64.RawURLEncoding.EncodeToString(pub))
		return err
	}
	pub, err := base64.RawURLEncoding.DecodeString(packfeed.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("基础包内置公钥无效")
	}
	file, err := prepare(opt, path, pub)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, file)
	return err
}
