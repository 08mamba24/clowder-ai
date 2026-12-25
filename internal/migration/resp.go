package migration

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// resp.go is a minimal read-only RESP2 client, just enough to introspect the
// v1 cat-cafe Redis (SCAN / HGETALL / SMEMBERS / GET / TYPE) without adding
// a Redis dependency to the pure Go + SQLite tree (ADR 001). It refuses to
// issue anything outside the read whitelist so migration tooling can never
// mutate v1 state.
//
// It assumes the v1 Redis listens without AUTH on loopback with database 0,
// as the v1 runtime configures it. AUTH/SELECT are deliberately not
// implemented: a passworded or non-zero-DB v1 Redis fails fast at PING
// instead of silently reading partial state.
const redisDefaultTimeout = 15 * time.Second

var redisReadCommands = map[string]bool{
	"PING": true, "SCAN": true, "HGETALL": true, "HMGET": true, "GET": true,
	"SMEMBERS": true, "ZRANGE": true, "LRANGE": true, "TYPE": true, "DBSIZE": true,
}

type redisRO struct {
	conn net.Conn
	br   *bufio.Reader
	bw   *bufio.Writer
}

func dialRedisRO(addr string) (*redisRO, error) {
	conn, err := net.DialTimeout("tcp", addr, redisDefaultTimeout)
	if err != nil {
		return nil, fmt.Errorf("dial redis %s: %w", addr, err)
	}
	c := &redisRO{conn: conn, br: bufio.NewReader(conn), bw: bufio.NewWriter(conn)}
	if _, err := c.cmd("PING"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ping redis %s: %w", addr, err)
	}
	return c, nil
}

func (c *redisRO) Close() error { return c.conn.Close() }

// cmd sends one command and reads one reply. Only whitelisted read commands
// are allowed.
func (c *redisRO) cmd(args ...string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("empty redis command")
	}
	if !redisReadCommands[strings.ToUpper(args[0])] {
		return nil, fmt.Errorf("refusing non-read redis command %q", args[0])
	}
	if err := c.conn.SetDeadline(time.Now().Add(redisDefaultTimeout)); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&buf, "$%d\r\n%s\r\n", len(a), a)
	}
	if _, err := c.bw.Write(buf.Bytes()); err != nil {
		return nil, err
	}
	if err := c.bw.Flush(); err != nil {
		return nil, err
	}
	return readReply(c.br)
}

// scanAll runs the SCAN cursor loop for one MATCH pattern.
func (c *redisRO) scanAll(pattern string) ([]string, error) {
	out := []string{}
	cursor := "0"
	for {
		reply, err := c.cmd("SCAN", cursor, "MATCH", pattern, "COUNT", "500")
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", pattern, err)
		}
		arr, ok := reply.([]any)
		if !ok || len(arr) != 2 {
			return nil, fmt.Errorf("scan %s: unexpected reply shape", pattern)
		}
		next, _ := arr[0].(string)
		keys, _ := arr[1].([]any)
		for _, k := range keys {
			if s, ok := k.(string); ok {
				out = append(out, s)
			}
		}
		cursor = next
		if cursor == "0" {
			return out, nil
		}
	}
}

// hgetall reads one hash as a map; a missing key yields an empty map.
func (c *redisRO) hgetall(key string) (map[string]string, error) {
	reply, err := c.cmd("HGETALL", key)
	if err != nil {
		return nil, fmt.Errorf("hgetall %s: %w", key, err)
	}
	out := map[string]string{}
	if reply == nil {
		return out, nil
	}
	arr, ok := reply.([]any)
	if !ok {
		return nil, fmt.Errorf("hgetall %s: unexpected reply shape", key)
	}
	for i := 0; i+1 < len(arr); i += 2 {
		f, _ := arr[i].(string)
		v, _ := arr[i+1].(string)
		out[f] = v
	}
	return out, nil
}

// members reads the member list of a key regardless of its Redis type:
// set/zset/list yield their items, a string yields itself, a hash yields its
// values, a missing key yields nothing.
func (c *redisRO) members(key string) ([]string, error) {
	tReply, err := c.cmd("TYPE", key)
	if err != nil {
		return nil, fmt.Errorf("type %s: %w", key, err)
	}
	switch strings.ToLower(fmt.Sprint(tReply)) {
	case "none":
		return nil, nil
	case "set":
		reply, err := c.cmd("SMEMBERS", key)
		if err != nil {
			return nil, err
		}
		return replyStrings(reply), nil
	case "zset":
		reply, err := c.cmd("ZRANGE", key, "0", "-1")
		if err != nil {
			return nil, err
		}
		return replyStrings(reply), nil
	case "list":
		reply, err := c.cmd("LRANGE", key, "0", "-1")
		if err != nil {
			return nil, err
		}
		return replyStrings(reply), nil
	case "string":
		reply, err := c.cmd("GET", key)
		if err != nil {
			return nil, err
		}
		if s, ok := reply.(string); ok {
			return []string{s}, nil
		}
		return nil, nil
	case "hash":
		m, err := c.hgetall(key)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(m))
		for _, v := range m {
			out = append(out, v)
		}
		sort.Strings(out)
		return out, nil
	default:
		return nil, fmt.Errorf("key %s: unsupported type %q", key, fmt.Sprint(tReply))
	}
}

func replyStrings(reply any) []string {
	arr, ok := reply.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func readReply(r *bufio.Reader) (any, error) {
	line, err := readLine(r)
	if err != nil {
		return nil, err
	}
	t, body := line[0], string(line[1:len(line)-2])
	switch t {
	case '+':
		return body, nil
	case '-':
		return nil, errors.New("redis error: " + body)
	case ':':
		n, err := strconv.ParseInt(body, 10, 64)
		if err != nil {
			return nil, err
		}
		return n, nil
	case '$':
		n, err := strconv.Atoi(body)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf[:n]), nil
	case '*':
		n, err := strconv.Atoi(body)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			v, err := readReply(r)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown reply type %q", string(t))
}

func readLine(r *bufio.Reader) ([]byte, error) {
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	if len(line) < 2 || line[len(line)-2] != '\r' {
		return nil, errors.New("malformed redis reply line")
	}
	return line, nil
}
