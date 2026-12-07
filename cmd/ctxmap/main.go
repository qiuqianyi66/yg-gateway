// ctxmap CLI：对一条已经落盘的 LLM 请求体做上下文构成分析。
//
// 用法：
//
//	ctxmap -file req.json          # 读文件
//	type req.json | ctxmap          # 读 stdin
//	ctxmap -file req.json -json     # 输出机器可读 JSON
//
// 存在的意义：网关的 reqlog 不存 body，无法事后判断一条 42 万 token 的
// 请求里 token 到底花在哪。把抓到的 body 落到文件后用本命令分析，就能得到
// 「类型 × 位置」的分布，作为上下文编排/压缩决策的真实依据。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"yg-gateway/internal/ctxmap"
)

func main() {
	file := flag.String("file", "", "请求体 JSON 文件路径；留空则读 stdin")
	asJSON := flag.Bool("json", false, "输出机器可读 JSON 而非简报")
	flag.Parse()

	var body []byte
	var err error
	if *file != "" {
		body, err = os.ReadFile(*file)
	} else {
		body, err = io.ReadAll(os.Stdin)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取失败: %v\n", err)
		os.Exit(1)
	}

	m, err := ctxmap.Analyze(body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "分析失败: %v\n", err)
		os.Exit(1)
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(m); err != nil {
			fmt.Fprintf(os.Stderr, "编码失败: %v\n", err)
			os.Exit(1)
		}
		return
	}
	fmt.Print(m.String())
}
