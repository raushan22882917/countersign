package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/connstring"
)

// Mongo deletes one collection in the database its address names.
type Mongo struct{ file string }

func newMongo(c AccountCfg) (*Mongo, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	return &Mongo{c.TokenFile}, nil
}

func mongoConfig(address string) (*options.ClientOptions, *connstring.ConnString, error) {
	cs, err := connstring.ParseAndValidate(address) // looks up the hosts of a mongodb+srv address
	if err != nil {
		return nil, nil, errors.New("the MongoDB address is not valid") // the reason could show the password
	}
	if cs.Database == "" {
		return nil, nil, errors.New("the MongoDB address does not name a database")
	}
	o := options.Client().ApplyURI(address)
	if o.Validate() != nil {
		return nil, nil, errors.New("the MongoDB address is not valid")
	}
	if o.TLSConfig == nil {
		for _, h := range cs.Hosts {
			if host, _, err := net.SplitHostPort(h); err == nil {
				h = host
			}
			if !nearby(h) {
				return nil, nil, errors.New("this address does not encrypt the connection. Add tls=true to it")
			}
		}
	}
	// Never send a change twice.
	return o.SetRetryWrites(false).SetServerSelectionTimeout(15 * time.Second).SetConnectTimeout(15 * time.Second), cs, nil
}

func (m *Mongo) open(ctx context.Context, f func(*mongo.Database, []string) error) error {
	b, err := os.ReadFile(m.file)
	if err != nil {
		return errors.New("the database address file cannot be read")
	}
	o, cs, err := mongoConfig(strings.TrimSpace(string(b)))
	if err != nil {
		return err
	}
	c, err := mongo.Connect(o)
	if err != nil {
		return errors.New("the MongoDB address is not valid")
	}
	defer c.Disconnect(context.WithoutCancel(ctx))
	return f(c.Database(cs.Database), cs.Hosts)
}

// explainMongo is like explain: known means the server itself refused.
func explainMongo(err error) (msg string, known bool) {
	var c mongo.CommandError
	if errors.As(err, &c) && c.Code != 0 && !c.HasErrorLabel("NetworkError") {
		return "MongoDB refused: " + c.Message, true
	}
	return "the database did not answer", false
}

func (m *Mongo) Check(ctx context.Context) error {
	return m.open(ctx, func(db *mongo.Database, _ []string) error {
		if _, err := db.ListCollectionNames(ctx, bson.D{}); err != nil {
			msg, _ := explainMongo(err)
			return errors.New(msg)
		}
		return nil
	})
}

func (m *Mongo) Inspect(ctx context.Context, op string, p map[string]string) (facts map[string]string, err error) {
	if op != "mongodb.collection.drop" {
		return nil, errors.New("operation not supported")
	}
	err = m.open(ctx, func(db *mongo.Database, hosts []string) error {
		all, err := db.ListCollectionSpecifications(ctx, bson.D{})
		if err != nil {
			msg, _ := explainMongo(err)
			return errors.New(msg)
		}
		id, views := "", []string{}
		for _, s := range all {
			if s.Name == p["collection"] && s.Type == "collection" && s.UUID != nil {
				id = hex.EncodeToString(s.UUID.Data)
			}
			var o struct {
				ViewOn string `bson:"viewOn"`
			}
			if bson.Unmarshal(s.Options, &o) == nil && o.ViewOn == p["collection"] {
				views = append(views, s.Name)
			}
		}
		if id == "" {
			return errors.New("there is no such collection, or this login cannot see it")
		}
		var st struct {
			Size    int64 `bson:"size"`
			Indexes int64 `bson:"nindexes"`
		}
		if err := db.RunCommand(ctx, bson.D{{Key: "collStats", Value: p["collection"]}}).Decode(&st); err != nil {
			msg, _ := explainMongo(err)
			return errors.New(msg)
		}
		slices.Sort(views)
		slices.Sort(hosts)
		facts = map[string]string{"Database": db.Name(), "Host": strings.Join(hosts, ", "), "Collection ID": id, "Size": roughly(st.Size), "Indexes": fmt.Sprint(st.Indexes), "Views that use it": orNone(strings.Join(views, ", "))}
		return nil
	})
	return facts, err
}

func (m *Mongo) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	if op != "mongodb.collection.drop" {
		return "", errors.New("operation not supported")
	}
	err := m.open(ctx, func(db *mongo.Database, _ []string) error {
		if err := db.Client().Ping(ctx, nil); err != nil { // nothing was sent yet, so this is a plain failure
			msg, _ := explainMongo(err)
			return errors.New(msg)
		}
		if err := db.RunCommand(ctx, bson.D{{Key: "drop", Value: p["collection"]}}).Err(); err != nil {
			msg, known := explainMongo(err)
			if known {
				return errors.New(msg)
			}
			return fmt.Errorf("%w: %s", errUnknown, msg)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return "Collection deleted", nil
}
