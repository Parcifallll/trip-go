package kafka

import "github.com/twmb/franz-go/pkg/kgo"

type headerCarrier struct {
	headers *[]Header
}

func (c headerCarrier) Get(key string) string {
	for _, h := range *c.headers {
		if h.Key == key {
			return string(h.Value)
		}
	}

	return ""
}

func (c headerCarrier) Set(key, value string) {
	for i, h := range *c.headers {
		if h.Key == key {
			(*c.headers)[i].Value = []byte(value)
			return
		}
	}

	*c.headers = append(*c.headers, Header{Key: key, Value: []byte(value)})
}

func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(*c.headers))
	for _, h := range *c.headers {
		keys = append(keys, h.Key)
	}

	return keys
}

func toKgoHeaders(headers []Header) []kgo.RecordHeader {
	out := make([]kgo.RecordHeader, 0, len(headers))
	for _, h := range headers {
		out = append(out, kgo.RecordHeader{Key: h.Key, Value: h.Value})
	}

	return out
}

func fromKgoHeaders(headers []kgo.RecordHeader) []Header {
	out := make([]Header, 0, len(headers))
	for _, h := range headers {
		out = append(out, Header{Key: h.Key, Value: h.Value})
	}

	return out
}
