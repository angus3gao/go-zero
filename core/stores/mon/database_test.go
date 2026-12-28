package mon

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx/logtest"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

func TestDatabaseSharedClient(t *testing.T) {
	client, err := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:1").SetDirect(true))
	require.NoError(t, err)
	Inject(t.Name(), client)
	a, err := NewDatabase(t.Name(), "a")
	require.NoError(t, err)
	b, err := NewDatabase(t.Name(), "b")
	require.NoError(t, err)
	require.NoError(t, a.Close())
	require.NoError(t, a.Close())
	c, err := NewDatabase(t.Name(), "c")
	require.NoError(t, err)
	require.Same(t, client, c.database.Client())
	require.NoError(t, c.Close())
	collections := make([]Collection, 32)
	var wg sync.WaitGroup
	for i := range collections {
		wg.Add(1)
		go func() { defer wg.Done(); collections[i] = b.Collection("users") }()
	}
	wg.Wait()
	for _, coll := range collections {
		require.Same(t, collections[0], coll)
	}
	require.NoError(t, b.Close())
	_, ok := clientManager.Load(t.Name())
	require.False(t, ok)
}

func TestCreateIndexConflict(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   int
		msg    string
		logged bool
	}{
		{"legacy server", 85, "Index with name: name_1 already exists with different options", true},
		{"recent server", 86, "An existing index has the same name as the requested index.", false},
		{"duplicate data", 11000, "E11000 duplicate key error", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			logs := logtest.NewCollector(t)
			opts := options.Client()
			opts.Deployment = drivertest.NewMockDeployment(bson.D{
				{Key: "ok", Value: 0},
				{Key: "code", Value: test.code},
				{Key: "errmsg", Value: test.msg},
			})
			client, err := mongo.Connect(opts)
			require.NoError(t, err)
			Inject(t.Name(), client)
			db, err := NewDatabase(t.Name(), "db")
			require.NoError(t, err)
			defer db.Close()
			err = db.CreateIndex(t.Context(), "users", true, "name")
			if test.logged {
				require.NoError(t, err)
				require.Contains(t, logs.String(), "was not applied")
			} else {
				require.ErrorContains(t, err, test.msg)
			}
		})
	}
}
