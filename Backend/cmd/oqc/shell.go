package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"golang.org/x/term"
	"io"
	"os"
	"os/signal"
	"time"
)

func (a *client) shell() error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("shell 需要交互终端，请分配 PTY")
	}
	handle := ""
	send := func(op string, body object) (object, error) { return a.terminalOp(handle, op, body) }
	res, err := send("open", object{})
	if err != nil {
		return err
	}
	handle, _ = res["handle"].(string)
	if handle == "" {
		return errors.New("终端缺少会话标识")
	}
	defer send("close", object{})
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	prior, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer term.Restore(fd, prior)
	fmt.Fprint(os.Stderr, "已连接，Ctrl+] 退出。\r\n")
	done := make(chan struct{})
	defer close(done)
	input := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		for {
			buf := make([]byte, 16384)
			n, e := os.Stdin.Read(buf)
			if n > 0 {
				select {
				case input <- buf[:n]:
				case <-done:
					return
				}
			}
			if e != nil {
				readErr <- e
				return
			}
		}
	}()
	var width, height int
	resize := func() error {
		w, h, e := term.GetSize(int(os.Stdout.Fd()))
		if e != nil || w < 2 || h < 2 || w == width && h == height {
			return nil
		}
		width, height = w, h
		_, e = send("resize", object{"rows": min(h, 500), "cols": min(w, 1000)})
		return e
	}
	if e := resize(); e != nil {
		return e
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	poll := time.NewTimer(0)
	defer poll.Stop()
	for {
		select {
		case <-interrupt:
			return nil
		case e := <-readErr:
			if e == io.EOF {
				return nil
			}
			return e
		case b := <-input:
			data, _, exit := bytes.Cut(b, []byte{29})
			if len(data) > 0 {
				if _, e := send("write", object{"data": base64.StdEncoding.EncodeToString(data)}); e != nil {
					return e
				}
			}
			if exit {
				return nil
			}
			poll.Reset(0)
		case <-tick.C:
			if e := resize(); e != nil {
				return e
			}
		case <-poll.C:
			r, e := send("read", object{})
			if e != nil {
				return e
			}
			s, _ := r["data"].(string)
			b, e := base64.StdEncoding.DecodeString(s)
			if e != nil {
				return e
			}
			if len(b) > 0 {
				if _, e = os.Stdout.Write(b); e != nil {
					return e
				}
				poll.Reset(0)
			} else {
				poll.Reset(65 * time.Millisecond)
			}
			if r["eof"] == true {
				return nil
			}
		}
	}
}

func (a *client) terminalOp(handle, op string, body object) (object, error) {
	body["op"] = op
	if handle != "" {
		body["handle"] = handle
	}
	v, err := a.call("POST", "/guest/terminal", body)
	if err != nil {
		return nil, err
	}
	envelope, _ := v.(object)
	if op == "open" || op == "read" {
		if result, ok := envelope["result"].(object); ok {
			return result, nil
		}
	} else if envelope["result"] == true {
		return nil, nil
	}
	return nil, fmt.Errorf("终端 %s 响应异常", op)
}
