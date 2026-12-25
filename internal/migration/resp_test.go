package migration

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
)

// fakeRedis is an in-process RESP2 server with scripted replies, enough to
// exercise the read-only client without a real Redis.
type fakeRedis struct {
	addr string
}

func startFakeRedis(t *testing.T, handle func(args []string) string) *fakeRedis {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fr := &fakeRedis{addr: ln.Addr().String()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				for {
					args, err := readFakeCommand(br)
					if err != nil {
						return
					}
					if _, err := c.Write([]byte(handle(args))); err != nil {
						return
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return fr
}

func readFakeCommand(r *bufio.Reader) ([]string, error) {
	head, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	head = strings.TrimSpace(head)
	if !strings.HasPrefix(head, "*") {
		return nil, fmt.Errorf("expected array header, got %q", head)
	}
	n, err := strconv.Atoi(head[1:])
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, n)
	for i := 0; i < n; i++ {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimSpace(hdr)
		if !strings.HasPrefix(hdr, "$") {
			return nil, fmt.Errorf("expected bulk header, got %q", hdr)
		}
		ln, err := strconv.Atoi(hdr[1:])
		if err != nil {
			return nil, err
		}
		if ln < 0 {
			args = append(args, "")
			continue
		}
		buf := make([]byte, ln+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:ln]))
	}
	return args, nil
}

func respSimple(s string) string { return "+" + s + "\r\n" }

func respError(s string) string { return "-" + s + "\r\n" }

func respBulk(s string) string { return "$" + strconv.Itoa(len(s)) + "\r\n" + s + "\r\n" }

func respNil() string { return "$-1\r\n" }

func respNilArray() string { return "*-1\r\n" }

func respArray(items ...string) string {
	var b strings.Builder
	b.WriteString("*" + strconv.Itoa(len(items)) + "\r\n")
	for _, item := range items {
		b.WriteString(respBulk(item))
	}
	return b.String()
}

// respScanReply builds the nested SCAN reply shape: [cursor, [keys...]].
func respScanReply(cursor string, keys []string) string {
	var b strings.Builder
	b.WriteString("*2\r\n")
	b.WriteString(respBulk(cursor))
	b.WriteString("*" + strconv.Itoa(len(keys)) + "\r\n")
	for _, k := range keys {
		b.WriteString(respBulk(k))
	}
	return b.String()
}

func TestRedisROPingAndScan(t *testing.T) {
	t.Parallel()
	scans := 0
	fr := startFakeRedis(t, func(args []string) string {
		switch args[0] {
		case "PING":
			return respSimple("PONG")
		case "SCAN":
			scans++
			if scans == 1 {
				return respScanReply("5", []string{"cat-cafe:task:a", "cat-cafe:task:b"})
			}
			return respScanReply("0", []string{"cat-cafe:task:c"})
		}
		return respError("ERR unexpected " + args[0])
	})
	c, err := dialRedisRO(fr.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	keys, err := c.scanAll("cat-cafe:task:*")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 3 || keys[0] != "cat-cafe:task:a" || keys[2] != "cat-cafe:task:c" {
		t.Fatalf("unexpected keys: %v", keys)
	}
	if scans != 2 {
		t.Fatalf("expected cursor loop of 2 scans, got %d", scans)
	}
}

func TestRedisROHGETALLAndMembers(t *testing.T) {
	t.Parallel()
	fr := startFakeRedis(t, func(args []string) string {
		switch {
		case args[0] == "PING":
			return respSimple("PONG")
		case args[0] == "HGETALL" && args[1] == "h1":
			return respArray("id", "x1", "status", "todo")
		case args[0] == "HGETALL" && args[1] == "missing":
			return respNilArray()
		case args[0] == "TYPE" && args[1] == "s1":
			return respSimple("set")
		case args[0] == "SMEMBERS" && args[1] == "s1":
			return respArray("inv-2", "inv-1")
		case args[0] == "TYPE" && args[1] == "z1":
			return respSimple("zset")
		case args[0] == "ZRANGE" && args[1] == "z1":
			return respArray("a", "b")
		case args[0] == "TYPE" && args[1] == "str1":
			return respSimple("string")
		case args[0] == "GET" && args[1] == "str1":
			return respBulk("solo")
		case args[0] == "TYPE" && args[1] == "gone":
			return respSimple("none")
		}
		return respError("ERR unexpected " + strings.Join(args, " "))
	})
	c, err := dialRedisRO(fr.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	h1, err := c.hgetall("h1")
	if err != nil {
		t.Fatal(err)
	}
	if h1["id"] != "x1" || h1["status"] != "todo" {
		t.Fatalf("unexpected hash: %v", h1)
	}
	missing, err := c.hgetall("missing")
	if err != nil || len(missing) != 0 {
		t.Fatalf("missing key should map to empty: %v %v", missing, err)
	}
	s1, err := c.members("s1")
	if err != nil || len(s1) != 2 || s1[0] != "inv-2" {
		t.Fatalf("unexpected members: %v %v", s1, err)
	}
	z1, err := c.members("z1")
	if err != nil || len(z1) != 2 {
		t.Fatalf("unexpected zset members: %v %v", z1, err)
	}
	str1, err := c.members("str1")
	if err != nil || len(str1) != 1 || str1[0] != "solo" {
		t.Fatalf("unexpected string member: %v %v", str1, err)
	}
	gone, err := c.members("gone")
	if err != nil || gone != nil {
		t.Fatalf("missing key should yield nil: %v %v", gone, err)
	}
}

func TestRedisRORefusesWritesAndErrors(t *testing.T) {
	t.Parallel()
	fr := startFakeRedis(t, func(args []string) string {
		if args[0] == "PING" {
			return respSimple("PONG")
		}
		return respError("ERR boom")
	})
	c, err := dialRedisRO(fr.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.cmd("DEL", "cat-cafe:task:a"); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("write command must be refused: %v", err)
	}
	if _, err := c.cmd("DBSIZE"); err == nil || !strings.Contains(err.Error(), "redis error: ERR boom") {
		t.Fatalf("server error must surface: %v", err)
	}
}
