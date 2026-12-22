package main

import (
	"fmt"
	"sync"

	"github.com/go-logr/logr"
)

// systemMessage is a "system" log line (see common.LogSystem and common.LogSystemError) that is shown in the HTML report.
type systemMessage struct {
	Level     int
	Kind      string
	Name      string
	Namespace string
	Details   string
}

// systemMessages collects the system messages that the wrapped logger emits.
// Only messages that the wrapped logger emits are collected, so the report follows the --verbosity flag.
type systemMessages struct {
	mutex    sync.Mutex
	messages []systemMessage
}

func (c *systemMessages) add(message systemMessage) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.messages = append(c.messages, message)
}

func (c *systemMessages) all() []systemMessage {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return append([]systemMessage(nil), c.messages...)
}

// collectSystemMessages returns a logger that behaves like logger and also records its system messages.
func collectSystemMessages(logger logr.Logger) (logr.Logger, *systemMessages) {
	collector := &systemMessages{}
	return logr.New(&collectingSink{inner: logger.GetSink(), collector: collector}), collector
}

type collectingSink struct {
	inner     logr.LogSink
	collector *systemMessages
	values    []any
}

func (s *collectingSink) Init(logr.RuntimeInfo) {}

func (s *collectingSink) Enabled(level int) bool { return s.inner.Enabled(level) }

func (s *collectingSink) Info(level int, msg string, keysAndValues ...any) {
	s.record(level, msg, nil, keysAndValues)
	s.inner.Info(level, msg, keysAndValues...)
}

func (s *collectingSink) Error(err error, msg string, keysAndValues ...any) {
	s.record(0, msg, err, keysAndValues)
	s.inner.Error(err, msg, keysAndValues...)
}

func (s *collectingSink) WithValues(keysAndValues ...any) logr.LogSink {
	return &collectingSink{
		inner:     s.inner.WithValues(keysAndValues...),
		collector: s.collector,
		values:    append(append([]any(nil), s.values...), keysAndValues...),
	}
}

func (s *collectingSink) WithName(name string) logr.LogSink {
	return &collectingSink{inner: s.inner.WithName(name), collector: s.collector, values: s.values}
}

func (s *collectingSink) record(level int, msg string, err error, keysAndValues []any) {
	if msg != "system" {
		return
	}
	message := systemMessage{Level: level}
	var extras string
	for _, pairs := range [][]any{s.values, keysAndValues} {
		for i := 0; i+1 < len(pairs); i += 2 {
			key, ok := pairs[i].(string)
			if !ok {
				continue
			}
			value := fmt.Sprint(pairs[i+1])
			switch key {
			case "component":
			case "details":
				message.Details = value
			case "kind":
				message.Kind = value
			case "name":
				message.Name = value
			case "namespace":
				message.Namespace = value
			default:
				extras += fmt.Sprintf(" %s=%s", key, value)
			}
		}
	}
	if err != nil {
		message.Details += ": " + err.Error()
	}
	message.Details += extras
	s.collector.add(message)
}
