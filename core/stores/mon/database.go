package mon

import (
	"context"
	"strings"
	"sync"

	"github.com/zeromicro/go-zero/core/breaker"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	mongoOptions "go.mongodb.org/mongo-driver/v2/mongo/options"
)

type (
	Database struct {
		name string

		database    *mongo.Database
		brk         breaker.Breaker
		opts        []Option
		collections sync.Map
		close       func() error
	}
)

func MustNewDatabase(uri, db, collection string, opts ...Option) *Database {
	database, err := NewDatabase(uri, db, opts...)
	logx.Must(err)
	return database
}

func NewDatabase(uri, db string, opts ...Option) (*Database, error) {
	cli, release, err := acquireClient(uri, opts...)
	if err != nil {
		return nil, err
	}

	name := strings.Join([]string{uri, db}, "/")
	brk := breaker.GetBreaker(uri)
	dbHandle := newDatabase(name, cli.Database(db), brk, opts...)
	dbHandle.close = release
	return dbHandle, nil
}

func newDatabase(name string, database *mongo.Database, brk breaker.Breaker,
	opts ...Option) *Database {
	return &Database{
		name:     name,
		database: database,
		brk:      brk,
		opts:     opts,
	}
}

// Close releases this handle. Other databases and models may still use the client.
func (db *Database) Close() error {
	if db.close == nil {
		return nil
	}
	return db.close()
}

func (db *Database) Collection(collection string) Collection {
	if coll, ok := db.collections.Load(collection); ok {
		return coll.(Collection)
	}
	coll, _ := db.collections.LoadOrStore(collection, newCollection(db.database.Collection(collection), db.brk))
	return coll.(Collection)
}

// CreateIndex creates an ascending index on fields. If MongoDB reports that the
// index exists with different options, the existing index is kept and the
// conflict is logged, so that it does not stop a service from starting. Any
// other error is returned, including the conflicts of recent MongoDB versions.
func (db *Database) CreateIndex(ctx context.Context, collection string, unique bool, fields ...string) error {
	keys := bson.D{}
	for _, field := range fields {
		keys = append(keys, bson.E{Key: field, Value: 1})
	}
	_, err := db.Collection(collection).Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    keys,
		Options: mongoOptions.Index().SetUnique(unique),
	})
	if err != nil && strings.Contains(err.Error(), "with different options") {
		logx.WithContext(ctx).Errorf("index on %s.%s %v (unique: %t) was not applied, the existing index is kept: %v",
			db.name, collection, fields, unique, err)
		return nil
	}
	return err
}
