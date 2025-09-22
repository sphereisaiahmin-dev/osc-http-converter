package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hypebeast/go-osc/osc"
)

const httpMethodGet = "GET"

var placeholderPattern = regexp.MustCompile(`\{(\d+)\}`)

// Run initializes the OSC server and starts bridging messages to HTTP.
func Run(cfg *Config) error {
	return RunContext(context.Background(), cfg)
}

// RunContext starts the OSC to HTTP bridge and blocks until the context is
// canceled or the server stops.
func RunContext(ctx context.Context, cfg *Config) error {
	if ctx == nil {
		ctx = context.Background()
	}

	if len(cfg.Routes) == 0 {
		return fmt.Errorf("configuration must include at least one route")
	}

	eventLogger, err := NewEventLogger(&cfg.Logging)
	if err != nil {
		return fmt.Errorf("initialize event logger: %w", err)
	}
	defer eventLogger.Close()
	log.Printf("event logging destination: %s", cfg.Logging.Destination)

	baseURL, err := url.Parse(cfg.HTTP.BaseURL)
	if err != nil {
		return fmt.Errorf("invalid http.base_url: %w", err)
	}

	client := &http.Client{Timeout: cfg.HTTP.Timeout}
	dispatcher := osc.NewStandardDispatcher()

	for _, route := range cfg.Routes {
		route := route
		if route.Address == "" {
			log.Printf("skipping route with empty address: %+v", route)
			continue
		}

		if err := dispatcher.AddMsgHandler(route.Address, func(msg *osc.Message) {
			safeLogEvent(eventLogger, LogEntry{
				Timestamp:    time.Now().UTC(),
				Event:        eventOSCReceived,
				OSCAddress:   msg.Address,
				OSCArguments: formatOSCArguments(msg.Arguments),
			})
			if err := handleMessage(client, baseURL, &cfg.HTTP, &route, msg, eventLogger); err != nil {
				log.Printf("error handling OSC message %s: %v", msg.Address, err)
			}
		}); err != nil {
			return fmt.Errorf("register OSC handler for %s: %w", route.Address, err)
		}

		description := route.Path
		if route.Description != "" {
			description = route.Description
		}
		method := route.Method
		if method == "" {
			method = httpMethodGet
		}
		log.Printf("mapped OSC %s to %s %s", route.Address, strings.ToUpper(method), description)
	}

	conn, err := net.ListenPacket("udp", cfg.OSC.ListenAddress)
	if err != nil {
		return err
	}
	defer conn.Close()

	if udpConn, ok := conn.(*net.UDPConn); ok {
		if err := udpConn.SetReadBuffer(1 << 20); err != nil {
			log.Printf("warning: unable to increase UDP read buffer: %v", err)
		}
	}

	actualAddr := conn.LocalAddr().String()
	server := &osc.Server{Addr: actualAddr, Dispatcher: dispatcher}
	log.Printf("listening for OSC on %s", actualAddr)

	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(conn)
	}()

	if done := ctx.Done(); done != nil {
		select {
		case err := <-errCh:
			if err == nil || isClosedNetworkError(err) {
				return nil
			}
			return err
		case <-done:
			if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				log.Printf("error closing OSC listener: %v", err)
			}
			err := <-errCh
			if err == nil || isClosedNetworkError(err) {
				return nil
			}
			return err
		}
	}

	err = <-errCh
	if err == nil || isClosedNetworkError(err) {
		return nil
	}
	return err
}

func handleMessage(client *http.Client, baseURL *url.URL, httpCfg *HTTPConfig, route *RouteConfig, msg *osc.Message, eventLogger EventLogger) error {
	args := formatOSCArguments(msg.Arguments)
	method := strings.ToUpper(route.Method)
	if method == "" {
		method = httpMethodGet
	}

	targetURL, err := buildTargetURL(baseURL, route, msg)
	if err != nil {
		safeLogEvent(eventLogger, LogEntry{
			Timestamp:    time.Now().UTC(),
			Event:        eventHTTPFailure,
			OSCAddress:   msg.Address,
			OSCArguments: args,
			HTTPMethod:   method,
			Error:        fmt.Sprintf("build request URL: %v", err),
		})
		return fmt.Errorf("build request URL: %w", err)
	}

	bodyReader, err := buildBody(route, msg)
	if err != nil {
		safeLogEvent(eventLogger, LogEntry{
			Timestamp:    time.Now().UTC(),
			Event:        eventHTTPFailure,
			OSCAddress:   msg.Address,
			OSCArguments: args,
			HTTPMethod:   method,
			HTTPURL:      targetURL.String(),
			Error:        fmt.Sprintf("build request body: %v", err),
		})
		return fmt.Errorf("build request body: %w", err)
	}

	req, err := http.NewRequest(method, targetURL.String(), bodyReader)
	if err != nil {
		safeLogEvent(eventLogger, LogEntry{
			Timestamp:    time.Now().UTC(),
			Event:        eventHTTPFailure,
			OSCAddress:   msg.Address,
			OSCArguments: args,
			HTTPMethod:   method,
			HTTPURL:      targetURL.String(),
			Error:        fmt.Sprintf("create request: %v", err),
		})
		return fmt.Errorf("create request: %w", err)
	}

	for key, value := range route.Headers {
		rendered, err := applyTemplate(value, msg.Arguments)
		if err != nil {
			safeLogEvent(eventLogger, LogEntry{
				Timestamp:    time.Now().UTC(),
				Event:        eventHTTPFailure,
				OSCAddress:   msg.Address,
				OSCArguments: args,
				HTTPMethod:   method,
				HTTPURL:      targetURL.String(),
				Error:        fmt.Sprintf("render header %s: %v", key, err),
			})
			return fmt.Errorf("render header %s: %w", key, err)
		}
		req.Header.Set(key, rendered)
	}

	if httpCfg.Username != "" || httpCfg.Password != "" {
		req.SetBasicAuth(httpCfg.Username, httpCfg.Password)
	}

	log.Printf("sending %s %s", req.Method, req.URL)

	resp, err := client.Do(req)
	if err != nil {
		safeLogEvent(eventLogger, LogEntry{
			Timestamp:    time.Now().UTC(),
			Event:        eventHTTPFailure,
			OSCAddress:   msg.Address,
			OSCArguments: args,
			HTTPMethod:   req.Method,
			HTTPURL:      req.URL.String(),
			Error:        fmt.Sprintf("perform request: %v", err),
		})
		return fmt.Errorf("perform request: %w", err)
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		log.Printf("warning: failed to drain response body: %v", err)
	}

	if resp.StatusCode >= 400 {
		safeLogEvent(eventLogger, LogEntry{
			Timestamp:    time.Now().UTC(),
			Event:        eventHTTPFailure,
			OSCAddress:   msg.Address,
			OSCArguments: args,
			HTTPMethod:   req.Method,
			HTTPURL:      req.URL.String(),
			HTTPStatus:   resp.Status,
			Error:        fmt.Sprintf("HTTP request failed with status %s", resp.Status),
		})
		return fmt.Errorf("HTTP request failed with status %s", resp.Status)
	}

	log.Printf("completed %s %s -> %s", req.Method, req.URL, resp.Status)
	safeLogEvent(eventLogger, LogEntry{
		Timestamp:    time.Now().UTC(),
		Event:        eventHTTPSuccess,
		OSCAddress:   msg.Address,
		OSCArguments: args,
		HTTPMethod:   req.Method,
		HTTPURL:      req.URL.String(),
		HTTPStatus:   resp.Status,
	})
	return nil
}

func safeLogEvent(eventLogger EventLogger, entry LogEntry) {
	if eventLogger == nil {
		return
	}
	if err := eventLogger.Log(entry); err != nil {
		log.Printf("error writing event log: %v", err)
	}
}

func formatOSCArguments(args []interface{}) []string {
	if len(args) == 0 {
		return nil
	}
	rendered := make([]string, len(args))
	for i, arg := range args {
		rendered[i] = fmt.Sprint(arg)
	}
	return rendered
}

func buildTargetURL(baseURL *url.URL, route *RouteConfig, msg *osc.Message) (*url.URL, error) {
	path := route.Path
	if path == "" {
		path = "/"
	}
	renderedPath, err := applyTemplate(path, msg.Arguments)
	if err != nil {
		return nil, fmt.Errorf("render path: %w", err)
	}

	rel, err := url.Parse(renderedPath)
	if err != nil {
		return nil, fmt.Errorf("parse path: %w", err)
	}

	target := baseURL.ResolveReference(rel)
	query := target.Query()

	for key, value := range route.Query {
		rendered, err := applyTemplate(value, msg.Arguments)
		if err != nil {
			return nil, fmt.Errorf("render query parameter %s: %w", key, err)
		}
		query.Set(key, rendered)
	}

	target.RawQuery = query.Encode()
	return target, nil
}

func buildBody(route *RouteConfig, msg *osc.Message) (io.Reader, error) {
	if route.Body == "" {
		return nil, nil
	}

	rendered, err := applyTemplate(route.Body, msg.Arguments)
	if err != nil {
		return nil, err
	}

	return strings.NewReader(rendered), nil
}

func applyTemplate(template string, args []interface{}) (string, error) {
	if template == "" {
		return "", nil
	}

	var renderErr error
	replaced := placeholderPattern.ReplaceAllStringFunc(template, func(match string) string {
		if renderErr != nil {
			return match
		}

		submatches := placeholderPattern.FindStringSubmatch(match)
		if len(submatches) != 2 {
			renderErr = fmt.Errorf("invalid placeholder %q", match)
			return match
		}

		idx, err := strconv.Atoi(submatches[1])
		if err != nil {
			renderErr = fmt.Errorf("invalid placeholder %q: %w", match, err)
			return match
		}

		if idx < 0 || idx >= len(args) {
			renderErr = fmt.Errorf("placeholder %q out of range", match)
			return match
		}

		return fmt.Sprint(args[idx])
	})

	return replaced, renderErr
}

func isClosedNetworkError(err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, net.ErrClosed) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if opErr.Err == nil {
			return false
		}
		if errors.Is(opErr.Err, net.ErrClosed) {
			return true
		}
		if strings.Contains(opErr.Err.Error(), "use of closed network connection") {
			return true
		}
	}
	return strings.Contains(err.Error(), "use of closed network connection")
}
