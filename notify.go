package main

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// mailConfig 与贴吧/雨课堂项目共用的 notify.ini [smtp] 配置
type mailConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	To       string
}

// loadMailConfig 读取 notify.ini; 路径由 NOTIFY_INI 指定, 默认当前目录 notify.ini
func loadMailConfig() (*mailConfig, error) {
	path := os.Getenv("NOTIFY_INI")
	if path == "" {
		path = "notify.ini"
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mc := &mailConfig{Host: "smtp.qq.com", Port: "465"}
	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.Trim(line, "[]"))
			continue
		}
		if section != "smtp" {
			continue
		}
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k, v := strings.TrimSpace(kv[0]), strings.TrimSpace(kv[1])
		switch k {
		case "host":
			mc.Host = v
		case "port":
			mc.Port = v
		case "user":
			mc.User = v
		case "password":
			mc.Password = v
		case "to":
			mc.To = v
		}
	}
	if mc.User == "" || mc.Password == "" || mc.To == "" {
		return nil, fmt.Errorf("%s 缺少 user/password/to", path)
	}
	return mc, nil
}

// sendMail SSL 直连 SMTP 发信; CACERT_FILE 可附加 CA 包(CentOS 7 系统根证书过旧时使用)
func sendMail(cfg *mailConfig, subject, body string) error {
	rootCAs, err := x509.SystemCertPool()
	if err != nil || rootCAs == nil {
		rootCAs = x509.NewCertPool()
	}
	if p := os.Getenv("CACERT_FILE"); p != "" {
		if pem, err := os.ReadFile(p); err == nil {
			rootCAs.AppendCertsFromPEM(pem)
		} else {
			logger.Warn("读取 CACERT_FILE 失败: ", err.Error())
		}
	}
	addr := net.JoinHostPort(cfg.Host, cfg.Port)
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 30 * time.Second}, "tcp", addr,
		&tls.Config{ServerName: cfg.Host, RootCAs: rootCAs})
	if err != nil {
		return err
	}
	defer conn.Close()
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Auth(smtp.PlainAuth("", cfg.User, cfg.Password, cfg.Host)); err != nil {
		return err
	}
	if err := c.Mail(cfg.User); err != nil {
		return err
	}
	if err := c.Rcpt(cfg.To); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	msg := "From: " + cfg.User + "\r\n" +
		"To: " + cfg.To + "\r\n" +
		"Subject: =?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(subject)) + "?=\r\n" +
		"Date: " + time.Now().Format(time.RFC1123Z) + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		base64.StdEncoding.EncodeToString([]byte(body)) + "\r\n"
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// notifyError 发送错误邮件; 未配置或发送失败只告警, 不阻塞主流程
func notifyError(reason, detail string) {
	cfg, err := loadMailConfig()
	if err != nil {
		logger.Warn("错误邮件未发送: ", err.Error())
		return
	}
	hostname, _ := os.Hostname()
	body := fmt.Sprintf("时间: %s\n主机: %s\n错误: %s\n\n%s\n",
		time.Now().Format("2006-01-02 15:04:05"), hostname, reason, detail)
	var lastErr error
	for i := 0; i < 2; i++ {
		if lastErr = sendMail(cfg, "[B站风纪] 运行出错: "+reason, body); lastErr == nil {
			logger.Info("错误邮件已发送")
			return
		}
		time.Sleep(5 * time.Second)
	}
	logger.Warn("错误邮件发送失败: ", lastErr.Error())
}

// fatal 记录错误并发送告警邮件后退出
func fatal(v ...interface{}) {
	msg := fmt.Sprint(v...)
	logger.Error(msg)
	notifyError(shortReason(msg), msg)
	os.Exit(1)
}

// shortReason 截取错误摘要用于邮件主题
func shortReason(msg string) string {
	runes := []rune(msg)
	if len(runes) > 40 {
		return string(runes[:40]) + "..."
	}
	return msg
}
