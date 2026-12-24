package workspace_test

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"github.com/mailang/mailang-server/pkg/apperr"
)

// fakeUsers 模拟「当前请求者是谁」。
//
// 关键：它必须能返回**不同**的用户，否则测不出越权。
type fakeUsers struct {
	id string
}

func (f fakeUsers) CurrentUserID(ctx context.Context) (string, error) {
	return f.id, nil
}

func openMemberDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/member.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&wsmod.Workspace{}, &wsmod.Member{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func statusOf(err error) int {
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return appErr.Status
	}
	return 0
}

// 跨空间访问必须被拒：改 X-Workspace-Id 头不能切到别人的空间。
func TestResolveForUserRejectsNonMember(t *testing.T) {
	db := openMemberDB(t)
	ctx := context.Background()

	owner := uuid.NewString()
	stranger := uuid.NewString()

	svc := wsmod.NewService(db)
	ownerWS, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "拥有者空间"})
	if err != nil {
		t.Fatalf("create owner ws: %v", err)
	}
	otherWS, err := svc.Create(ctx, stranger, wsmod.CreateInput{Name: "别人的空间"})
	if err != nil {
		t.Fatalf("create other ws: %v", err)
	}

	// 拥有者访问自己的空间：必须通过。
	if _, err := svc.ResolveForUser(ctx, ownerWS.ID, owner); err != nil {
		t.Fatalf("owner should access own workspace: %v", err)
	}
	// 拥有者访问别人的空间：必须被拒。
	_, err = svc.ResolveForUser(ctx, otherWS.ID, owner)
	if statusOf(err) != 403 {
		t.Fatalf("expected 403 for cross-workspace access, got %v (status %d)", err, statusOf(err))
	}
	// 陌生人访问别人的空间：同样被拒。
	_, err = svc.ResolveForUser(ctx, otherWS.ID, stranger)
	if err != nil {
		t.Fatalf("owner-of-other should access own workspace: %v", err)
	}
	_, err = svc.ResolveForUser(ctx, ownerWS.ID, stranger)
	if statusOf(err) != 403 {
		t.Fatalf("expected 403 for stranger, got %v (status %d)", err, statusOf(err))
	}
}

// 成员（非 owner）可以访问；被移除后立即失效。
func TestRequireMemberHonorsMemberRows(t *testing.T) {
	db := openMemberDB(t)
	ctx := context.Background()

	owner := uuid.NewString()
	member := uuid.NewString()

	svc := wsmod.NewService(db)
	ws, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "共享空间"})
	if err != nil {
		t.Fatalf("create ws: %v", err)
	}
	if err := db.Create(&wsmod.Member{
		ID: uuid.NewString(), WorkspaceID: ws.ID, UserID: member, Role: "member",
	}).Error; err != nil {
		t.Fatalf("create member: %v", err)
	}

	if err := svc.RequireMember(ctx, ws.ID, member); err != nil {
		t.Fatalf("member should be allowed: %v", err)
	}
	// 移除成员行后立刻失效。
	if err := db.Where("workspace_id = ? AND user_id = ?", ws.ID, member).Delete(&wsmod.Member{}).Error; err != nil {
		t.Fatalf("remove member: %v", err)
	}
	if err := svc.RequireMember(ctx, ws.ID, member); statusOf(err) != 403 {
		t.Fatalf("expected 403 after removal, got %v", err)
	}
}

// EnsureOwnerMember 不能再把非所有者写进成员表。
//
// 旧实现是无条件插入：任何人只要把请求头指到别人的空间，
// 就会被自动加进那个空间的成员表——成员校验直接被击穿。
func TestEnsureOwnerMemberDoesNotAddNonOwner(t *testing.T) {
	db := openMemberDB(t)
	ctx := context.Background()

	owner := uuid.NewString()
	stranger := uuid.NewString()

	svc := wsmod.NewService(db)
	ws, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "拥有者空间"})
	if err != nil {
		t.Fatalf("create ws: %v", err)
	}
	// 删掉所有成员行，模拟「成员行缺失」的老数据。
	if err := db.Where("workspace_id = ?", ws.ID).Delete(&wsmod.Member{}).Error; err != nil {
		t.Fatalf("clear members: %v", err)
	}

	// 陌生人调用：不能被写进成员表。
	if err := svc.EnsureOwnerMember(ctx, ws.ID, stranger); err != nil {
		t.Fatalf("ensure owner member: %v", err)
	}
	var n int64
	if err := db.Model(&wsmod.Member{}).Where("workspace_id = ? AND user_id = ?", ws.ID, stranger).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("stranger was auto-added as member (%d rows)", n)
	}

	// 所有者调用：应该补齐成员行。
	if err := svc.EnsureOwnerMember(ctx, ws.ID, owner); err != nil {
		t.Fatalf("ensure owner member: %v", err)
	}
	if err := db.Model(&wsmod.Member{}).Where("workspace_id = ? AND user_id = ?", ws.ID, owner).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("owner member row missing (%d rows)", n)
	}
}

// 列表只返回可访问的空间。
func TestListForUserFiltersInaccessibleSpaces(t *testing.T) {
	db := openMemberDB(t)
	ctx := context.Background()

	owner := uuid.NewString()
	stranger := uuid.NewString()

	svc := wsmod.NewService(db)
	mine, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "我的空间"})
	if err != nil {
		t.Fatalf("create mine: %v", err)
	}
	theirs, err := svc.Create(ctx, stranger, wsmod.CreateInput{Name: "别人空间"})
	if err != nil {
		t.Fatalf("create theirs: %v", err)
	}

	items, err := svc.ListForUser(ctx, owner)
	if err != nil {
		t.Fatalf("list for user: %v", err)
	}
	if len(items) != 1 || items[0].ID != mine.ID {
		t.Fatalf("unexpected accessible workspaces: %+v", items)
	}
	// 全部空间仍然能列出来（内部/测试用），但按用户过滤后不是它。
	all, err := svc.List(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("unfiltered list: %+v %v", all, err)
	}
	_ = theirs
}

// 单用户场景不回归：唯一用户对所有自己创建的空间都有权访问。
func TestSingleUserKeepsAccessToOwnWorkspaces(t *testing.T) {
	db := openMemberDB(t)
	ctx := context.Background()

	owner := uuid.NewString()
	svc := wsmod.NewService(db)
	first, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "空间一"})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := svc.Create(ctx, owner, wsmod.CreateInput{Name: "空间二"})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}

	for _, id := range []string{first.ID, second.ID} {
		if _, err := svc.ResolveForUser(ctx, id, owner); err != nil {
			t.Fatalf("owner should access %s: %v", id, err)
		}
	}
	// 空 id → 落到可访问的最早空间。
	def, err := svc.ResolveForUser(ctx, "", owner)
	if err != nil || def.ID != first.ID {
		t.Fatalf("default resolution: %+v %v", def, err)
	}
}

// 当前用户没有可访问空间时，返回 404 而不是随便给一个。
func TestResolveForUserWithoutAnyWorkspaceReturns404(t *testing.T) {
	db := openMemberDB(t)
	ctx := context.Background()

	svc := wsmod.NewService(db)
	if _, err := svc.Create(ctx, uuid.NewString(), wsmod.CreateInput{Name: "别人空间"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err := svc.ResolveForUser(ctx, "", uuid.NewString())
	if statusOf(err) != 404 {
		t.Fatalf("expected 404, got %v (status %d)", err, statusOf(err))
	}
}

// 未接入身份模块时，Current 走旧路径（不回归既有测试）。
func TestResolveWithoutIdentityKeepsOldBehavior(t *testing.T) {
	db := openMemberDB(t)
	ctx := context.Background()

	svc := wsmod.NewService(db)
	ws, err := svc.Create(ctx, uuid.NewString(), wsmod.CreateInput{Name: "空间"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Resolve(ctx, ws.ID); err != nil {
		t.Fatalf("resolve without identity: %v", err)
	}
}
