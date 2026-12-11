package repo

import (
	"context"
	"errors"

	"github.com/godyy/ggs/internal/infra/mongo/models"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// ErrServerNotFound 服务器不存在.
var ErrServerNotFound = errors.New("server not found")

type Server struct {
	col *mongo.Collection
}

func NewServer(db *mongo.Database) *Server {
	return &Server{
		col: db.Collection(models.CollServer),
	}
}

// CreateServer 创建服务器
func (s *Server) CreateServer(ctx context.Context, server *models.Server) error {
	if _, err := s.col.InsertOne(ctx, server); err != nil {
		return err
	}
	return nil
}

// GetServer 根据ID获取服务器
func (s *Server) GetServer(ctx context.Context, id int64) (*models.Server, error) {
	var server models.Server
	if err := s.col.FindOne(ctx, bson.M{"id": id}).Decode(&server); err != nil {
		return nil, err
	}

	return &server, nil
}

// GetAllServers 获取所有服务器
func (s *Server) GetAllServers(ctx context.Context) ([]*models.Server, error) {
	cursor, err := s.col.Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"_id": 0}))
	if err != nil {
		return nil, err
	}

	var servers []*models.Server
	cursor.SetBatchSize(100)
	if err := cursor.All(ctx, &servers); err != nil {
		return nil, err
	}

	return servers, nil
}

// ListServers 分页获取服务器列表, 返回当前页数据与总服务器数量.
func (s *Server) ListServers(ctx context.Context, skip, limit int64) ([]*models.Server, int64, error) {
	total, err := s.col.CountDocuments(ctx, bson.M{})
	if err != nil {
		return nil, 0, err
	}

	opts := options.Find().
		SetProjection(bson.M{"_id": 0}).
		SetSort(bson.D{{Key: "id", Value: 1}}).
		SetSkip(skip).
		SetLimit(limit)
	cursor, err := s.col.Find(ctx, bson.M{}, opts)
	if err != nil {
		return nil, 0, err
	}

	var servers []*models.Server
	cursor.SetBatchSize(100)
	if err := cursor.All(ctx, &servers); err != nil {
		return nil, 0, err
	}

	return servers, total, nil
}

// GetAllServerIds 获取所有服务器ID列表
func (s *Server) GetAllServerIds(ctx context.Context) ([]int64, error) {
	var ids []int64
	if err := s.col.Distinct(ctx, "id", bson.M{}).Decode(&ids); err != nil {
		return nil, err
	}
	return ids, nil
}

// GetServerHosts 获取 逻辑服->物理服 映射, hostId 未设置时按恒等映射回退到 id.
func (s *Server) GetServerHosts(ctx context.Context) (map[int64]int64, error) {
	servers, err := s.GetAllServers(ctx)
	if err != nil {
		return nil, err
	}

	hosts := make(map[int64]int64, len(servers))
	for _, server := range servers {
		host := server.HostId
		if host <= 0 {
			host = server.ID
		}
		hosts[server.ID] = host
	}
	return hosts, nil
}

// SetServerHost 设置服务器(逻辑服)的物理服归属.
func (s *Server) SetServerHost(ctx context.Context, id, hostId int64) error {
	res, err := s.col.UpdateOne(ctx, bson.M{"id": id}, bson.M{"$set": bson.M{"hostId": hostId}})
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrServerNotFound
	}
	return nil
}

// MigrateHost 将物理服 fromHostId 上的全部逻辑服批量改归属到 toHostId, 返回受影响的逻辑服数量.
// 同时覆盖恒等映射情形: hostId 缺省(<=0)且自身 id 恰为 fromHostId 的逻辑服.
func (s *Server) MigrateHost(ctx context.Context, fromHostId, toHostId int64) (int64, error) {
	res, err := s.col.UpdateMany(ctx,
		bson.M{"$or": []bson.M{
			{"hostId": fromHostId},
			{"id": fromHostId, "$or": []bson.M{
				{"hostId": bson.M{"$exists": false}},
				{"hostId": bson.M{"$lte": 0}},
			}},
		}},
		bson.M{"$set": bson.M{"hostId": toHostId}},
	)
	if err != nil {
		return 0, err
	}
	return res.ModifiedCount, nil
}
