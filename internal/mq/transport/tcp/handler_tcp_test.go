package tcp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/hoppermq/hopper/internal/events"
	"github.com/hoppermq/hopper/pkg/domain"
	"github.com/hoppermq/hopper/pkg/domain/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestNewTCP(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.DiscardHandler)

	tests := []struct {
		name    string
		opts    []Option
		wantErr string
	}{
		{
			name:    "error - no options",
			wantErr: "tcp transport: logger is required",
		},
		{
			name:    "error - logger only",
			opts:    []Option{WithLogger(logger)},
			wantErr: "tcp transport: config is required",
		},
		{
			name:    "error - no event bus",
			opts:    []Option{WithLogger(logger), WithConfig(&Config{})},
			wantErr: "tcp transport: event bus is required",
		},
		{
			name: "success - every required option supplied",
			opts: []Option{
				WithLogger(logger),
				WithConfig(&Config{ServiceName: "tcp-handler"}),
				WithEventBus(mocks.NewMockIEventBus(t)),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := NewTCP(tt.opts...)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				require.Nil(t, got)

				return
			}

			require.NoError(t, err)
			require.Equal(t, "tcp-handler", got.Name())
		})
	}
}

func newTestTCP(t *testing.T, port uint16) (*TCP, *events.EventBus) {
	t.Helper()

	eb, err := events.NewEventBus(events.WithConfig(&events.Config{}))
	require.NoError(t, err)

	transport, err := NewTCP(
		WithLogger(slog.New(slog.DiscardHandler)),
		WithConfig(&Config{ServiceName: "tcp-handler", Host: "127.0.0.1", Port: port}),
		WithEventBus(eb),
	)
	require.NoError(t, err)

	return transport, eb
}

func TestTCP_RunFailsWhenThePortIsTaken(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig

	taken, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	defer taken.Close()

	transport, _ := newTestTCP(t, uint16(taken.Addr().(*net.TCPAddr).Port))

	require.ErrorContains(t, transport.Run(t.Context()), "listen on")
	require.NoError(t, transport.Stop(t.Context()), "Stop must be safe after a failed Run")
}

func TestTCP_StopClosesOpenConnections(t *testing.T) {
	t.Parallel()

	transport, eb := newTestTCP(t, 0)
	connected := eb.Subscribe(string(domain.EventTypeNewConnection))

	require.NoError(t, transport.Run(t.Context()))

	conn, err := net.Dial("tcp", transport.listener.Addr().String())
	require.NoError(t, err)

	defer conn.Close()

	<-connected

	// The client stays idle, so its handler is blocked on a read.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	require.NoError(t, transport.Stop(ctx))

	_, err = conn.Read(make([]byte, 1))
	require.Error(t, err)
}

func TestTCP_ReadsMessagesArrivingTogether(t *testing.T) {
	t.Parallel()

	transport, eb := newTestTCP(t, 0)
	received := eb.Subscribe(string(domain.EventTypeReceiveMessage))

	require.NoError(t, transport.Run(t.Context()))

	conn, err := net.Dial("tcp", transport.listener.Addr().String())
	require.NoError(t, err)

	defer conn.Close()

	_, err = conn.Write([]byte("one\ntwo\n"))
	require.NoError(t, err)

	for _, want := range []string{"one\n", "two\n"} {
		select {
		case evt := <-received:
			require.Equal(t, want, string(evt.(*events.MessageReceivedEvent).Message))
		case <-time.After(5 * time.Second):
			t.Fatalf("message %q was not received", want)
		}
	}

	require.NoError(t, transport.Stop(t.Context()))
}

func TestTCP_Name(t *testing.T) {
	t.Parallel()

	tcp := &TCP{cfg: &Config{ServiceName: "tcp-handler"}}
	assert.Equal(t, "tcp-handler", tcp.Name())
}

func TestTCP_Stop(t *testing.T) {
	t.Parallel()
	type args struct {
		tcp *TCP
		ctx context.Context
	}

	tests := []struct {
		name    string
		args    args
		want    bool
		wantErr assert.ValueAssertionFunc
	}{
		{
			name: "Stop_Without_Run",
			args: args{
				tcp: &TCP{
					listener: &mockListener{
						acceptCh: make(chan acceptResult, 1),
						closeCh:  make(chan struct{}),
					},
					logger: slog.New(slog.NewJSONHandler(os.Stdout, nil)),
					eb:     mocks.NewMockIEventBus(t),
				},
				ctx: context.Background(),
			},
			want: true,
			wantErr: func(t assert.TestingT, value interface{}, msgAndArgs ...interface{}) bool {
				args := value.(args)

				stopErr := args.tcp.Stop(args.ctx)
				return assert.NoError(t, stopErr)
			},
		},
		{
			name: "Stop_With_Nil_Cancel",
			args: args{
				tcp: &TCP{
					listener: &mockListener{
						acceptCh: make(chan acceptResult, 1),
						closeCh:  make(chan struct{}),
					},
					logger: slog.New(slog.NewJSONHandler(os.Stdout, nil)),
					cancel: nil,
				},
				ctx: context.Background(),
			},
			want: true,
			wantErr: func(t assert.TestingT, value interface{}, msgAndArgs ...interface{}) bool {
				args := value.(args)

				stopErr := args.tcp.Stop(args.ctx)
				return assert.NoError(t, stopErr)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.args.tcp != nil)

			if tt.wantErr != nil {
				tt.wantErr(t, tt.args)
			}
		})
	}
}

func TestTCP_SendMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		message   []byte
		setupMock func(*mocks.MockConnection)
	}{
		{
			name:    "SendMessage_Successfully",
			message: []byte("test message"),
			setupMock: func(mockConn *mocks.MockConnection) {
				mockConn.On("SetWriteDeadline", mock.AnythingOfType("time.Time")).Return(nil).Once()
				mockConn.On("Write", []byte("test message")).Return(12, nil).Once()
			},
		},
		{
			name:    "SendMessage_With_Write_Error",
			message: []byte("failed message"),
			setupMock: func(mockConn *mocks.MockConnection) {
				mockConn.On("SetWriteDeadline", mock.AnythingOfType("time.Time")).Return(nil).Once()
				mockConn.On("Write", []byte("failed message")).Return(0, errors.New("write failed")).Once()
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tcp := &TCP{
				logger: slog.New(slog.NewJSONHandler(os.Stdout, nil)),
			}

			mockConn := mocks.NewMockConnection(t)
			tt.setupMock(mockConn)

			tcp.sendMessage(t.Context(), tt.message, mockConn)
		})
	}
}

func TestTCP_HandleMessageSending(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		message   []byte
		setupMock func(*mocks.MockConnection)
		canceled  bool
	}{
		{
			name:    "HandleMessageSending_With_SendMessageEvent",
			message: []byte("test message"),
			setupMock: func(mockConn *mocks.MockConnection) {
				mockConn.On("SetWriteDeadline", mock.AnythingOfType("time.Time")).Return(nil).Once()
				mockConn.On("Write", []byte("test message")).Return(12, nil).Once()
			},
			canceled: false,
		},
		{
			name:      "HandleMessageSending_With_Context_Cancel",
			message:   []byte("canceled message"),
			setupMock: func(mockConn *mocks.MockConnection) {},
			canceled:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tcp := &TCP{
				logger: slog.New(slog.NewJSONHandler(os.Stdout, nil)),
			}

			ctx := context.Background()
			if tt.canceled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(context.Background())
				cancel()
			}

			ch := make(chan domain.Event, 1)
			mockConn := mocks.NewMockConnection(t)

			tt.setupMock(mockConn)

			if !tt.canceled {
				ch <- &events.SendMessageEvent{
					ClientID:  "test-client",
					Conn:      mockConn,
					Message:   tt.message,
					Transport: domain.TransportTypeTCP,
					BaseEvent: events.BaseEvent{
						EventType: domain.EventTypeSendMessage,
					},
				}
			}
			close(ch)

			tcp.handleMessageSending(ctx, ch)
		})
	}
}

func TestTCP_ProcessConnection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		setupMocks func(*mocks.MockConnection, *mocks.MockIEventBus)
	}{
		{
			name: "ProcessConnection_Handles_Connection_Lifecycle_Correctly",
			setupMocks: func(mockConn *mocks.MockConnection, mockEB *mocks.MockIEventBus) {
				mockEB.On("Publish", mock.Anything, mock.MatchedBy(func(evt domain.Event) bool {
					newConnEvt, ok := evt.(*events.NewConnectionEvent)
					return ok && newConnEvt.Transport == domain.TransportTypeTCP
				})).Return(nil).Once()

				mockConn.On("Read", mock.AnythingOfType("[]uint8")).Return(0, io.EOF).Once()

				mockEB.On("Publish", mock.Anything, mock.MatchedBy(func(evt domain.Event) bool {
					disconnEvt, ok := evt.(*events.ClientDisconnectedEvent)
					return ok && disconnEvt.Transport == domain.TransportTypeTCP
				})).Return(nil).Once()

				mockConn.On("Close").Return(nil).Once()
			},
		},
		{
			name: "ProcessConnection_Handles_Successful_Message_Reading",
			setupMocks: func(mockConn *mocks.MockConnection, mockEB *mocks.MockIEventBus) {
				mockEB.On("Publish", mock.Anything, mock.MatchedBy(func(evt domain.Event) bool {
					newConnEvt, ok := evt.(*events.NewConnectionEvent)
					return ok && newConnEvt.Transport == domain.TransportTypeTCP
				})).Return(nil).Once()

				mockConn.On("Read", mock.AnythingOfType("[]uint8")).Run(func(args mock.Arguments) {
					buf := args[0].([]byte)
					data := []byte("hello world\n")
					copy(buf, data)
				}).Return(len("hello world\n"), nil).Once()

				mockEB.On("Publish", mock.Anything, mock.MatchedBy(func(evt domain.Event) bool {
					msgEvt, ok := evt.(*events.MessageReceivedEvent)
					return ok &&
						msgEvt.Transport == domain.TransportTypeTCP &&
						string(msgEvt.Message) == "hello world\n"
				})).Return(nil).Once()

				mockConn.On("Read", mock.AnythingOfType("[]uint8")).Return(0, io.EOF).Once()

				mockEB.On("Publish", mock.Anything, mock.MatchedBy(func(evt domain.Event) bool {
					disconnEvt, ok := evt.(*events.ClientDisconnectedEvent)
					return ok && disconnEvt.Transport == domain.TransportTypeTCP
				})).Return(nil).Once()

				mockConn.On("Close").Return(nil).Once()
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mockConn := mocks.NewMockConnection(t)
			mockEB := mocks.NewMockIEventBus(t)

			tcp := &TCP{
				logger: slog.New(slog.NewJSONHandler(os.Stdout, nil)),
				cfg:    &Config{ServiceName: "tcp-handler"},
				eb:     mockEB,
			}

			tt.setupMocks(mockConn, mockEB)
			tcp.processConnection(context.Background(), mockConn)
		})
	}
}

func TestTCP_ReceiveMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		setupMocks  func(*mocks.MockConnection, *mocks.MockIEventBus)
		expectError bool
	}{
		{
			name: "ReceiveMessage_Successfully",
			setupMocks: func(mockConn *mocks.MockConnection, mockEB *mocks.MockIEventBus) {
				mockConn.On("Read", mock.AnythingOfType("[]uint8")).Run(func(args mock.Arguments) {
					buf := args[0].([]byte)
					data := []byte("hello world\n")
					copy(buf, data)
				}).Return(len("hello world\n"), nil).Once()

				mockEB.On("Publish", mock.Anything, mock.MatchedBy(func(evt domain.Event) bool {
					msgEvt, ok := evt.(*events.MessageReceivedEvent)
					return ok &&
						msgEvt.Transport == domain.TransportTypeTCP &&
						string(msgEvt.Message) == "hello world\n"
				})).Return(nil).Once()
			},
			expectError: false,
		},
		{
			name: "ReceiveMessage_With_Connection_Reset",
			setupMocks: func(mockConn *mocks.MockConnection, mockEB *mocks.MockIEventBus) {
				mockConn.On("Read", mock.AnythingOfType("[]uint8")).Return(0, syscall.ECONNRESET).Once()

				mockEB.On("Publish", mock.Anything, mock.MatchedBy(func(evt domain.Event) bool {
					_, ok := evt.(*events.ClientDisconnectedEvent)
					return ok
				})).Return(nil).Once()
			},
			expectError: true,
		},
		{
			name: "ReceiveMessage_With_EOF",
			setupMocks: func(mockConn *mocks.MockConnection, mockEB *mocks.MockIEventBus) {
				mockConn.On("Read", mock.AnythingOfType("[]uint8")).Return(0, io.EOF).Once()

				mockEB.On("Publish", mock.Anything, mock.MatchedBy(func(evt domain.Event) bool {
					disconnEvt, ok := evt.(*events.ClientDisconnectedEvent)
					return ok && disconnEvt.Transport == domain.TransportTypeTCP
				})).Return(nil).Once()
			},
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mockConn := mocks.NewMockConnection(t)
			mockEB := mocks.NewMockIEventBus(t)

			tcp := &TCP{
				logger: slog.New(slog.NewJSONHandler(os.Stdout, nil)),
				cfg:    &Config{ServiceName: "tcp-handler"},
				eb:     mockEB,
			}

			tt.setupMocks(mockConn, mockEB)
			err := tcp.receiveMsg(context.Background(), mockConn, bufio.NewReader(mockConn))
			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

type mockListener struct {
	acceptCh chan acceptResult
	closeCh  chan struct{}
	closed   bool
}

type acceptResult struct {
	conn net.Conn
	err  error
}

func (m *mockListener) Accept() (net.Conn, error) {
	select {
	case result := <-m.acceptCh:
		return result.conn, result.err
	case <-m.closeCh:
		return nil, errors.New("listener closed")
	}
}

func (m *mockListener) Close() error {
	if !m.closed {
		close(m.closeCh)
		m.closed = true
	}
	return nil
}

func (m *mockListener) Addr() net.Addr {
	return &net.TCPAddr{
		IP:   net.ParseIP("127.0.0.1"),
		Port: 9091,
	}
}
