package server

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// sseSink 是有界缓冲的 SSE 推送汇：生产者（agent loop 回调）
// 只做非阻塞入队，专属 writer goroutine 串行写 socket。
// 慢客户端只堵自己的队列：队列满丢弃+计数，丢弃超限判定为
// 慢连接并回调 onSlow（上层取消 run 并断开），生产者永不被
// 慢客户端同步阻塞。
type sseSink struct {
	queue     chan []byte
	done      chan struct{}
	finishing chan struct{}
	write     func(frame []byte) error
	onSlow    func()
	dropLimit int64

	dropped  atomic.Int64
	broken   atomic.Bool
	slowOnce sync.Once
	finOnce  sync.Once
}

const (
	sseQueueSize    = 128
	sseDropLimit    = 128
	sseWriteTimeout = 5 * time.Second
)

func newSSESink(write func(frame []byte) error, onSlow func()) *sseSink {
	s := &sseSink{
		queue:     make(chan []byte, sseQueueSize),
		done:      make(chan struct{}),
		finishing: make(chan struct{}),
		write:     write,
		onSlow:    onSlow,
		dropLimit: sseDropLimit,
	}
	go s.run()
	return s
}

func (s *sseSink) run() {
	defer close(s.done)
	for {
		select {
		case frame := <-s.queue:
			if err := s.write(frame); err != nil {
				s.broken.Store(true)
				slog.Debug("SSE 写入失败，断开慢/失效连接", "err", err, "dropped", s.dropped.Load())
				return
			}
		case <-s.finishing:
			// 收尾：排空已入队帧（如 done 事件）后退出。
			for {
				select {
				case frame := <-s.queue:
					if err := s.write(frame); err != nil {
						s.broken.Store(true)
						return
					}
				default:
					return
				}
			}
		}
	}
}

// send 非阻塞入队一帧；队列满/已断开则丢弃计数，超限触发 onSlow。
func (s *sseSink) send(frame []byte) {
	if s.broken.Load() {
		return
	}
	select {
	case <-s.done:
		return
	default:
	}
	select {
	case s.queue <- frame:
	default:
		if s.dropped.Add(1) > s.dropLimit {
			s.slowOnce.Do(func() {
				slog.Warn("SSE 慢客户端丢弃超限，断开连接", "dropped", s.dropped.Load())
				s.broken.Store(true)
				if s.onSlow != nil {
					s.onSlow()
				}
			})
		}
	}
}

// finish 通知 writer 排空队列后退出，最多等 timeout（慢连接不拖住 handler）。
func (s *sseSink) finish(timeout time.Duration) {
	s.finOnce.Do(func() { close(s.finishing) })
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-s.done:
	case <-timer.C:
		s.broken.Store(true)
	}
}
