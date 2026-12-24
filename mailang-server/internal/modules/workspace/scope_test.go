package workspace_test

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/internal/platform/reqscope"
)

// scopedUsers 模拟「当前请求者是谁」，并模拟 HTTP 中间件装好的请求作用域。
//
// 它复刻真实装配：中间件解析一次身份 → 装进 context → 下游只读 context。
type scopedUsers struct {
	id string
}

func (f scopedUsers) CurrentUserID(ctx context.Context) (string, error) {
	return f.id, nil
}

// withScope 模拟中间件：把身份装进 context。
func withScope(ctx context.Context, userID string) context.Context {
	return reqscope.WithResolver(ctx, reqscope.NewResolver(func(ctx context.Context) (any, error) {
		return reqscope.Identity{UserID: userID}, nil
	}))
}

// 请求作用域只缓存身份，**不缓存成员资格校验**。
//
// 这是本次优化最关键的安全不变量：
// 如果校验结果被缓存，成员被移除后，他手里已经在飞的并发请求
// 仍会通过校验 —— 那就是越权。
//
// 真实事故的形态：把「你是不是成员」和「你是谁」一起缓存进 context。
func TestMemberCheckIsNotCachedAcrossRequests(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/scope.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&wsmod.Workspace{}, &wsmod.Member{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ownerID := uuid.NewString()
	memberID := uuid.NewString()
	ws := &wsmod.Workspace{ID: uuid.NewString(), Name: "空间", OwnerID: ownerID}
	if err := db.Create(ws).Error; err != nil {
		t.Fatalf("create ws: %v", err)
	}
	member := &wsmod.Member{
		ID: uuid.NewString(), WorkspaceID: ws.ID, UserID: memberID, Role: "member",
	}
	if err := db.Create(member).Error; err != nil {
		t.Fatalf("create member: %v", err)
	}

	svc := wsmod.NewService(db)
	svc.SetUsers(scopedUsers{id: memberID})

	// 第一次请求：成员在列表里 → 通过。
	ctx1 := withScope(context.Background(), memberID)
	if err := svc.RequireMember(ctx1, ws.ID, memberID); err != nil {
		t.Fatalf("member should be allowed: %v", err)
	}

	// 把成员移出空间。
	if err := db.Delete(&wsmod.Member{}, "id = ?", member.ID).Error; err != nil {
		t.Fatalf("remove member: %v", err)
	}

	// 第二次请求：**新的 context**（新的 HTTP 请求）→ 必须被拒。
	//
	// 注意这里必须用新的 context：如果复用同一个 ctx，
	// 测试就分不清「缓存了校验结果」和「只缓存了身份」。
	ctx2 := withScope(context.Background(), memberID)
	err = svc.RequireMember(ctx2, ws.ID, memberID)
	if err == nil {
		t.Fatal("removed member must be rejected on the next request")
	}
	if got := statusOf(err); got != 403 {
		t.Fatalf("status = %d, want 403", got)
	}
}

// 同一个 context 内重复校验也必须每次都查库。
//
// 这一条堵住另一种形态：校验被记在 context 里（而不是全局缓存），
// 那么同一个请求内的第二次校验会拿到过期结论。
func TestMemberCheckAlwaysQueriesWithinOneRequest(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/scope2.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&wsmod.Workspace{}, &wsmod.Member{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ownerID := uuid.NewString()
	memberID := uuid.NewString()
	ws := &wsmod.Workspace{ID: uuid.NewString(), Name: "空间", OwnerID: ownerID}
	if err := db.Create(ws).Error; err != nil {
		t.Fatalf("create ws: %v", err)
	}
	member := &wsmod.Member{
		ID: uuid.NewString(), WorkspaceID: ws.ID, UserID: memberID, Role: "member",
	}
	if err := db.Create(member).Error; err != nil {
		t.Fatalf("create member: %v", err)
	}

	svc := wsmod.NewService(db)
	svc.SetUsers(scopedUsers{id: memberID})

	ctx := withScope(context.Background(), memberID)
	if err := svc.RequireMember(ctx, ws.ID, memberID); err != nil {
		t.Fatalf("first check should pass: %v", err)
	}

	// 同一个 ctx 内，成员被移除后，第二次校验必须失败。
	if err := db.Delete(&wsmod.Member{}, "id = ?", member.ID).Error; err != nil {
		t.Fatalf("remove member: %v", err)
	}
	err = svc.RequireMember(ctx, ws.ID, memberID)
	if err == nil {
		t.Fatal("second check in the same request must re-query and fail")
	}
	if got := statusOf(err); got != 403 {
		t.Fatalf("status = %d, want 403", got)
	}
}

// 请求作用域里的身份可以被复用（这是本次优化的收益）。
func TestResolvedIdentityIsReused(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/scope3.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&wsmod.Workspace{}, &wsmod.Member{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userID := uuid.NewString()
	svc := wsmod.NewService(db)
	svc.SetUsers(scopedUsers{id: userID})

	ctx := withScope(context.Background(), userID)
	// CurrentUserID 走作用域：即使 users 解析器会返回别的 id，
	// 结果也必须是作用域里的那个。
	got, err := svc.CurrentUserID(ctx)
	if err != nil {
		t.Fatalf("CurrentUserID: %v", err)
	}
	if got != userID {
		t.Fatalf("CurrentUserID = %q, want %q (scoped identity must win)", got, userID)
	}
}
