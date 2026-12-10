// Command socket-check 检查开发容器的 Unix Socket 是否接受连接。
package main

import (
	"fmt"
	"net"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: socket-check SOCKET")
		os.Exit(2)
	}

	conn, err := net.DialTimeout("unix", os.Args[1], time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if err := conn.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
