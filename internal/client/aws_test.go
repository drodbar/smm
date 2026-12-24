package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type awsVersion struct {
	id      string
	stages  []string
	created time.Time
	text    *string
	binary  []byte
}

type awsSecret struct {
	entry    types.SecretListEntry
	versions []awsVersion
}

// fakeSecretsManager keeps secrets in memory and pages one item at a time, with
// an empty page first, so the adapter's pagination is always exercised.
type fakeSecretsManager struct {
	secrets []*awsSecret
	deletes []*secretsmanager.DeleteSecretInput
	lists   []*secretsmanager.ListSecretVersionIdsInput
}

var errAwsNotFound = &types.ResourceNotFoundException{Message: aws.String("not found")}

func page(token *string, total int) (index int, next *string) {
	if token == nil {
		return -1, aws.String("0")
	}
	fmt.Sscan(*token, &index)
	if index+1 < total {
		next = aws.String(fmt.Sprint(index + 1))
	}
	return index, next
}

func (f *fakeSecretsManager) find(id *string) (*awsSecret, error) {
	for _, s := range f.secrets {
		if *s.entry.ARN == *id {
			return s, nil
		}
	}
	return nil, errAwsNotFound
}

func (f *fakeSecretsManager) ListSecrets(_ context.Context, in *secretsmanager.ListSecretsInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.ListSecretsOutput, error) {
	i, next := page(in.NextToken, len(f.secrets))
	out := &secretsmanager.ListSecretsOutput{NextToken: next}
	if i >= 0 && i < len(f.secrets) {
		out.SecretList = []types.SecretListEntry{f.secrets[i].entry}
	}
	return out, nil
}

func (f *fakeSecretsManager) ListSecretVersionIds(_ context.Context, in *secretsmanager.ListSecretVersionIdsInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.ListSecretVersionIdsOutput, error) {
	f.lists = append(f.lists, in)
	s, err := f.find(in.SecretId)
	if err != nil {
		return nil, err
	}
	i, next := page(in.NextToken, len(s.versions))
	out := &secretsmanager.ListSecretVersionIdsOutput{NextToken: next}
	if i >= 0 && i < len(s.versions) {
		v := s.versions[i]
		out.Versions = []types.SecretVersionsListEntry{{VersionId: aws.String(v.id), VersionStages: v.stages, CreatedDate: aws.Time(v.created)}}
	}
	return out, nil
}

func (f *fakeSecretsManager) DescribeSecret(_ context.Context, in *secretsmanager.DescribeSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.DescribeSecretOutput, error) {
	s, err := f.find(in.SecretId)
	if err != nil {
		return nil, err
	}
	e := s.entry
	return &secretsmanager.DescribeSecretOutput{
		ARN: e.ARN, Name: e.Name, Description: e.Description, KmsKeyId: e.KmsKeyId, Tags: e.Tags,
		CreatedDate: e.CreatedDate, LastChangedDate: e.LastChangedDate, LastAccessedDate: e.LastAccessedDate,
		RotationEnabled: e.RotationEnabled,
	}, nil
}

func (f *fakeSecretsManager) CreateSecret(_ context.Context, in *secretsmanager.CreateSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error) {
	if in.SecretString != nil || in.SecretBinary != nil {
		return nil, errors.New("unexpected initial value")
	}
	arn := aws.String("arn:aws:secretsmanager:eu-west-1:1:secret:" + *in.Name + "-AbCdEf")
	f.secrets = append(f.secrets, &awsSecret{entry: types.SecretListEntry{ARN: arn, Name: in.Name}})
	return &secretsmanager.CreateSecretOutput{ARN: arn, Name: in.Name}, nil
}

func (f *fakeSecretsManager) DeleteSecret(_ context.Context, in *secretsmanager.DeleteSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.DeleteSecretOutput, error) {
	s, err := f.find(in.SecretId)
	if err != nil {
		return nil, err
	}
	f.deletes = append(f.deletes, in)
	s.entry.DeletedDate = aws.Time(time.Now())
	return &secretsmanager.DeleteSecretOutput{}, nil
}

func (f *fakeSecretsManager) GetSecretValue(_ context.Context, in *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	s, err := f.find(in.SecretId)
	if err != nil {
		return nil, err
	}
	for _, v := range s.versions {
		if in.VersionId == nil && len(v.stages) > 0 && v.stages[0] == awsCurrentStage || in.VersionId != nil && *in.VersionId == v.id {
			return &secretsmanager.GetSecretValueOutput{SecretString: v.text, SecretBinary: v.binary}, nil
		}
	}
	return nil, errAwsNotFound
}

func (f *fakeSecretsManager) PutSecretValue(_ context.Context, in *secretsmanager.PutSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.PutSecretValueOutput, error) {
	s, err := f.find(in.SecretId)
	if err != nil {
		return nil, err
	}
	for i := range s.versions {
		s.versions[i].stages = nil
	}
	s.versions = append(s.versions, awsVersion{
		id: fmt.Sprintf("v%d", len(s.versions)+1), stages: []string{awsCurrentStage},
		created: time.Unix(int64(len(s.versions)), 0), text: in.SecretString, binary: in.SecretBinary,
	})
	return &secretsmanager.PutSecretValueOutput{}, nil
}

var awsCtx = context.Background()

func awsWith(secrets ...*awsSecret) (*Aws, *fakeSecretsManager) {
	fake := &fakeSecretsManager{secrets: secrets}
	return &Aws{api: fake}, fake
}

func awsEntry(name string) types.SecretListEntry {
	return types.SecretListEntry{ARN: aws.String("arn:" + name), Name: aws.String(name)}
}

func TestAwsCapabilitiesDeclareItsGaps(t *testing.T) {
	adapter, _ := awsWith()

	assert.Equal(t, Capabilities{DeleteRecoveryDays: 30, ListingStaleness: 5 * time.Minute}, adapter.Capabilities())
	assert.ErrorIs(t, adapter.DestroySecretVersion(awsCtx, "arn:a", "v1"), errors.ErrUnsupported)
	assert.NoError(t, adapter.Close())
}

func TestAwsSecretsWalksEveryPageAndSkipsScheduledDeletions(t *testing.T) {
	created := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	full := awsEntry("full")
	full.CreatedDate = &created
	full.Description = aws.String("database")
	full.KmsKeyId = aws.String("alias/key")
	full.LastChangedDate = aws.Time(created.Add(time.Hour))
	full.RotationEnabled = aws.Bool(false)
	full.Tags = []types.Tag{{Key: aws.String("env"), Value: aws.String("prod")}}
	doomed := awsEntry("doomed")
	doomed.DeletedDate = &created
	adapter, _ := awsWith(&awsSecret{entry: full}, &awsSecret{entry: doomed}, &awsSecret{entry: awsEntry("bare")})

	secrets, err := adapter.Secrets(awsCtx)

	require.NoError(t, err)
	assert.Equal(t, []SecretInfo{
		{Name: "full", FullPath: "arn:full", CreateTime: created, Metadata: []MetadataSection{
			{Title: "Tags", Entries: map[string]string{"env": "prod"}},
			{Title: "Details", Entries: map[string]string{
				"Description":     "database",
				"KmsKeyId":        "alias/key",
				"LastChangedDate": "2025-03-01T11:00:00Z",
				"RotationEnabled": "false",
			}},
		}},
		{Name: "bare", FullPath: "arn:bare", Metadata: []MetadataSection{
			{Title: "Tags", Entries: map[string]string{}},
			{Title: "Details", Entries: map[string]string{}},
		}},
	}, secrets)
}

func TestAwsGetSecretInfoDescribesTheSecretLikeTheListing(t *testing.T) {
	entry := awsEntry("a")
	entry.Description = aws.String("database")
	entry.Tags = []types.Tag{{Key: aws.String("env"), Value: aws.String("prod")}}
	adapter, _ := awsWith(&awsSecret{entry: entry})
	listed, err := adapter.Secrets(awsCtx)
	require.NoError(t, err)

	info, err := adapter.GetSecretInfo(awsCtx, "arn:a")

	require.NoError(t, err)
	assert.Equal(t, listed[0], info)
}

func TestAwsVersionsAreNewestFirstWithCurrentTakenFromTheStageLabel(t *testing.T) {
	at := func(hour int) time.Time { return time.Date(2025, 1, 1, hour, 0, 0, 0, time.UTC) }
	adapter, fake := awsWith(&awsSecret{entry: awsEntry("a"), versions: []awsVersion{
		{id: "old", created: at(1)},
		{id: "pending", stages: []string{"AWSPENDING"}, created: at(4)},
		{id: "current", stages: []string{"AWSCURRENT", "blue"}, created: at(3)},
		{id: "previous", stages: []string{"AWSPREVIOUS"}, created: at(2)},
	}})

	versions, err := adapter.GetSecretVersions(awsCtx, "arn:a")

	require.NoError(t, err)
	assert.Equal(t, []Version{
		{ID: "pending", State: "AWSPENDING", CreatedAt: at(4)},
		{ID: "current", Current: true, State: "AWSCURRENT, blue", CreatedAt: at(3)},
		{ID: "previous", State: "AWSPREVIOUS", CreatedAt: at(2)},
		{ID: "old", State: "deprecated", CreatedAt: at(1)},
	}, versions)
	assert.True(t, aws.ToBool(fake.lists[0].IncludeDeprecated))
}

func TestAwsCreatedSecretHasNoContentUntilAVersionIsAdded(t *testing.T) {
	adapter, _ := awsWith()

	created, err := adapter.CreateSecret(awsCtx, "api-key")
	require.NoError(t, err)
	assert.Equal(t, "api-key", created.Name)
	assert.WithinDuration(t, time.Now(), created.CreateTime, time.Minute)

	_, err = adapter.GetSecret(awsCtx, created.FullPath)
	var notFound *types.ResourceNotFoundException
	assert.ErrorAs(t, err, &notFound)
	versions, err := adapter.GetSecretVersions(awsCtx, created.FullPath)
	require.NoError(t, err)
	assert.Empty(t, versions)

	require.NoError(t, adapter.AddSecretVersion(awsCtx, created.FullPath, []byte("one")))
	require.NoError(t, adapter.AddSecretVersion(awsCtx, created.FullPath, []byte("two")))

	value, err := adapter.GetSecret(awsCtx, created.FullPath)
	require.NoError(t, err)
	assert.Equal(t, "two", string(value))
	value, err = adapter.GetSecretVersion(awsCtx, created.FullPath, "v1")
	require.NoError(t, err)
	assert.Equal(t, "one", string(value))
}

func TestAwsStoresTextAsStringAndAnythingElseAsBinary(t *testing.T) {
	stored := &awsSecret{entry: awsEntry("a")}
	adapter, _ := awsWith(stored)
	binary := []byte{0xff, 0xfe, 0x00}

	require.NoError(t, adapter.AddSecretVersion(awsCtx, "arn:a", []byte("héllo")))
	require.NoError(t, adapter.AddSecretVersion(awsCtx, "arn:a", binary))

	assert.Equal(t, "héllo", aws.ToString(stored.versions[0].text))
	assert.Nil(t, stored.versions[0].binary)
	assert.Nil(t, stored.versions[1].text)
	value, err := adapter.GetSecret(awsCtx, "arn:a")
	require.NoError(t, err)
	assert.Equal(t, binary, value)
}

func TestAwsRejectsInputTheServiceWouldRefuse(t *testing.T) {
	stored := &awsSecret{entry: awsEntry("a")}
	adapter, _ := awsWith(stored)

	assert.Error(t, adapter.AddSecretVersion(awsCtx, "arn:a", nil))
	assert.Empty(t, stored.versions)

	_, err := adapter.GetSecretVersion(awsCtx, "arn:a", "")
	assert.ErrorIs(t, err, errEmptyVersionID)
}

func TestAwsDeleteSchedulesTheDeclaredRecoveryWindow(t *testing.T) {
	adapter, fake := awsWith(&awsSecret{entry: awsEntry("a")})

	require.NoError(t, adapter.DeleteSecret(awsCtx, "arn:a"))

	require.Len(t, fake.deletes, 1)
	assert.EqualValues(t, adapter.Capabilities().DeleteRecoveryDays, aws.ToInt64(fake.deletes[0].RecoveryWindowInDays))
	assert.Nil(t, fake.deletes[0].ForceDeleteWithoutRecovery)
	secrets, err := adapter.Secrets(awsCtx)
	require.NoError(t, err)
	assert.Empty(t, secrets)
}

func awsOverHTTP(t *testing.T, handler http.HandlerFunc) *Aws {
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	cfg := aws.Config{Region: "eu-west-1", Credentials: aws.AnonymousCredentials{}}
	return &Aws{api: secretsmanager.NewFromConfig(cfg, func(o *secretsmanager.Options) {
		o.BaseEndpoint = aws.String(server.URL)
	})}
}

func TestAwsErrorsKeepTheServiceErrorTypeAcrossTheWire(t *testing.T) {
	var operations []string
	adapter := awsOverHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		operations = append(operations, strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "secretsmanager."))
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"__type":"ResourceNotFoundException","message":"not found"}`))
	})
	var notFound *types.ResourceNotFoundException

	_, err := adapter.GetSecret(awsCtx, "arn:missing")
	assert.ErrorAs(t, err, &notFound)
	_, err = adapter.GetSecretInfo(awsCtx, "arn:missing")
	assert.ErrorAs(t, err, &notFound)
	_, err = adapter.GetSecretVersions(awsCtx, "arn:missing")
	assert.ErrorAs(t, err, &notFound)
	assert.ErrorAs(t, adapter.DeleteSecret(awsCtx, "arn:missing"), &notFound)
	assert.ErrorAs(t, adapter.AddSecretVersion(awsCtx, "arn:missing", []byte("x")), &notFound)
	assert.Equal(t, []string{"GetSecretValue", "DescribeSecret", "ListSecretVersionIds", "DeleteSecret", "PutSecretValue"}, operations)
}

func TestBoundedAwsCallGivesUpWhenTheProviderHangs(t *testing.T) {
	adapter := awsOverHTTP(t, func(_ http.ResponseWriter, r *http.Request) {
		// The server only notices the client hanging up once the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})

	_, err := Bounded(adapter, 200*time.Millisecond).GetSecret(awsCtx, "arn:a")

	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestNewAwsNeedsARegion(t *testing.T) {
	missing := t.TempDir() + "/none"
	for key, value := range map[string]string{
		"AWS_REGION": "", "AWS_DEFAULT_REGION": "", "AWS_PROFILE": "",
		"AWS_CONFIG_FILE": missing, "AWS_SHARED_CREDENTIALS_FILE": missing,
	} {
		t.Setenv(key, value)
	}

	_, err := NewAws("", "")
	assert.ErrorContains(t, err, "no AWS region")

	adapter, err := NewAws("", "eu-west-1")
	require.NoError(t, err)
	assert.NotNil(t, adapter.api)

	_, err = NewAws("absent-profile", "eu-west-1")
	assert.ErrorContains(t, err, "failed to load AWS configuration")
}
