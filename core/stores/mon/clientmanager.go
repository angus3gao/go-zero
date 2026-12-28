package mon

import (
	"context"
	"sync"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var clientManager sync.Map // URI -> *sharedClient

type sharedClient struct {
	sync.Mutex
	client *mongo.Client
	refs   int
}

// ClosableClient wraps *mongo.Client and provides a Close method.
type ClosableClient struct {
	*mongo.Client
}

// Close disconnects the underlying *mongo.Client.
func (cs *ClosableClient) Close() error {
	return cs.Client.Disconnect(context.Background())
}

// Inject injects a *mongo.Client into the client manager.
// Typically, this is used to inject a *mongo.Client for test purpose.
func Inject(key string, client *mongo.Client) {
	clientManager.Store(key, &sharedClient{client: client})
}

// Models have process lifetime and retain their reference.
func getClient(url string, opts ...Option) (*mongo.Client, error) {
	cli, _, err := acquireClient(url, opts...)
	return cli, err
}

func acquireClient(url string, opts ...Option) (*mongo.Client, func() error, error) {
	for {
		v, _ := clientManager.LoadOrStore(url, new(sharedClient))
		entry := v.(*sharedClient)
		entry.Lock()
		// The last owner may have released its reference while we waited.
		if current, _ := clientManager.Load(url); current != entry {
			entry.Unlock()
			continue
		}
		if entry.client == nil {
			cli, err := connect(url, opts...)
			if err != nil {
				clientManager.CompareAndDelete(url, entry)
				entry.Unlock()
				return nil, nil, err
			}
			entry.client = cli
		}
		entry.refs++
		entry.Unlock()

		release := sync.OnceValue(func() error {
			entry.Lock()
			entry.refs--
			last := entry.refs == 0
			if last {
				clientManager.CompareAndDelete(url, entry)
			}
			entry.Unlock()
			if last {
				return entry.client.Disconnect(context.Background())
			}
			return nil
		})
		return entry.client, release, nil
	}
}

func connect(url string, opts ...Option) (*mongo.Client, error) {
	o := options.Client().ApplyURI(url)
	defaultTimeoutOption()(o)
	for _, opt := range opts {
		opt(o)
	}
	cli, err := mongo.Connect(o)
	if err != nil {
		return nil, err
	}
	if err := cli.Ping(context.Background(), nil); err != nil {
		_ = cli.Disconnect(context.Background())
		return nil, err
	}
	return cli, nil
}
