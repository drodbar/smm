package client

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

const (
	// The longest window AWS allows, and its own default.
	awsRecoveryDays = 30
	// "ListSecrets is eventually consistent, however it might not reflect
	// changes from the last five minutes."
	// https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_ListSecrets.html
	awsListingStaleness = 5 * time.Minute
	awsCurrentStage     = "AWSCURRENT"
)

type secretsManagerAPI interface {
	secretsmanager.ListSecretsAPIClient
	secretsmanager.ListSecretVersionIdsAPIClient
	DescribeSecret(context.Context, *secretsmanager.DescribeSecretInput, ...func(*secretsmanager.Options)) (*secretsmanager.DescribeSecretOutput, error)
	CreateSecret(context.Context, *secretsmanager.CreateSecretInput, ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error)
	DeleteSecret(context.Context, *secretsmanager.DeleteSecretInput, ...func(*secretsmanager.Options)) (*secretsmanager.DeleteSecretOutput, error)
	GetSecretValue(context.Context, *secretsmanager.GetSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
	PutSecretValue(context.Context, *secretsmanager.PutSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.PutSecretValueOutput, error)
}

// Aws identifies a secret by its full ARN: a recreated name gets a new ARN, so
// a ref never silently points at a different secret.
type Aws struct {
	api secretsManagerAPI
}

// NewAws resolves credentials and region through the SDK's default chain;
// empty profile and region leave the choice to the environment.
func NewAws(profile, region string) (*Aws, error) {
	cfg, err := config.LoadDefaultConfig(context.Background(),
		config.WithSharedConfigProfile(profile),
		config.WithRegion(region),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS configuration: %w", err)
	}
	// Without a region the SDK only fails on the first call.
	if cfg.Region == "" {
		return nil, errors.New("no AWS region: set aws.region in the project entry, AWS_REGION or the profile's region")
	}
	return &Aws{api: secretsmanager.NewFromConfig(cfg)}, nil
}

func (a *Aws) Capabilities() Capabilities {
	return Capabilities{DeleteRecoveryDays: awsRecoveryDays, ListingStaleness: awsListingStaleness}
}

func (a *Aws) Close() error {
	return nil
}

func (a *Aws) Secrets(ctx context.Context) ([]SecretInfo, error) {
	var secrets []SecretInfo
	pages := secretsmanager.NewListSecretsPaginator(a.api, &secretsmanager.ListSecretsInput{MaxResults: aws.Int32(100)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to list secrets: %w", err)
		}
		for _, entry := range page.SecretList {
			// A lagging listing can still carry a secret already scheduled for deletion.
			if entry.DeletedDate == nil {
				secrets = append(secrets, awsSecretInfo(entry))
			}
		}
	}
	return secrets, nil
}

func (a *Aws) GetSecretInfo(ctx context.Context, ref SecretRef) (SecretInfo, error) {
	out, err := a.api.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: aws.String(string(ref))})
	if err != nil {
		return SecretInfo{}, fmt.Errorf("failed to get secret info: %w", err)
	}
	return awsSecretInfo(types.SecretListEntry{
		ARN:              out.ARN,
		Name:             out.Name,
		Description:      out.Description,
		KmsKeyId:         out.KmsKeyId,
		Tags:             out.Tags,
		CreatedDate:      out.CreatedDate,
		LastChangedDate:  out.LastChangedDate,
		LastAccessedDate: out.LastAccessedDate,
		RotationEnabled:  out.RotationEnabled,
	}), nil
}

func awsSecretInfo(entry types.SecretListEntry) SecretInfo {
	tags := make(map[string]string, len(entry.Tags))
	for _, tag := range entry.Tags {
		tags[aws.ToString(tag.Key)] = aws.ToString(tag.Value)
	}

	details := map[string]string{}
	set := func(key, value string) {
		if value != "" {
			details[key] = value
		}
	}
	date := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	set("Description", aws.ToString(entry.Description))
	set("KmsKeyId", aws.ToString(entry.KmsKeyId))
	set("LastChangedDate", date(entry.LastChangedDate))
	set("LastAccessedDate", date(entry.LastAccessedDate))
	if entry.RotationEnabled != nil {
		set("RotationEnabled", strconv.FormatBool(*entry.RotationEnabled))
	}

	return SecretInfo{
		Name:       aws.ToString(entry.Name),
		FullPath:   SecretRef(aws.ToString(entry.ARN)),
		CreateTime: aws.ToTime(entry.CreatedDate),
		Metadata: []MetadataSection{
			{Title: "Tags", Entries: tags},
			{Title: "Details", Entries: details},
		},
	}
}

// CreateSecret sends no value, so the secret has no version until the first
// AddSecretVersion.
func (a *Aws) CreateSecret(ctx context.Context, name string) (SecretInfo, error) {
	out, err := a.api.CreateSecret(ctx, &secretsmanager.CreateSecretInput{Name: aws.String(name)})
	if err != nil {
		return SecretInfo{}, fmt.Errorf("failed to create secret %q: %w", name, err)
	}
	// The response carries no creation date.
	now := time.Now()
	return awsSecretInfo(types.SecretListEntry{ARN: out.ARN, Name: out.Name, CreatedDate: &now}), nil
}

func (a *Aws) DeleteSecret(ctx context.Context, ref SecretRef) error {
	_, err := a.api.DeleteSecret(ctx, &secretsmanager.DeleteSecretInput{
		SecretId:             aws.String(string(ref)),
		RecoveryWindowInDays: aws.Int64(awsRecoveryDays),
	})
	if err != nil {
		return fmt.Errorf("failed to delete secret %q: %w", ref, err)
	}
	return nil
}

func (a *Aws) GetSecretVersions(ctx context.Context, ref SecretRef) ([]Version, error) {
	var versions []Version
	pages := secretsmanager.NewListSecretVersionIdsPaginator(a.api, &secretsmanager.ListSecretVersionIdsInput{
		SecretId:          aws.String(string(ref)),
		IncludeDeprecated: aws.Bool(true),
		MaxResults:        aws.Int32(100),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to list secret versions: %w", err)
		}
		for _, entry := range page.Versions {
			state := "deprecated"
			if len(entry.VersionStages) > 0 {
				state = strings.Join(entry.VersionStages, ", ")
			}
			versions = append(versions, Version{
				ID: VersionID(aws.ToString(entry.VersionId)),
				// Not the newest by date: AWSPENDING can be newer, and labels can be moved.
				Current:   slices.Contains(entry.VersionStages, awsCurrentStage),
				State:     state,
				CreatedAt: aws.ToTime(entry.CreatedDate),
			})
		}
	}
	// AWS documents no order.
	slices.SortStableFunc(versions, func(x, y Version) int { return y.CreatedAt.Compare(x.CreatedAt) })
	return versions, nil
}

func (a *Aws) GetSecret(ctx context.Context, ref SecretRef) ([]byte, error) {
	return a.value(ctx, ref, nil)
}

func (a *Aws) GetSecretVersion(ctx context.Context, ref SecretRef, id VersionID) ([]byte, error) {
	if id == "" {
		return nil, errEmptyVersionID
	}
	return a.value(ctx, ref, aws.String(string(id)))
}

func (a *Aws) value(ctx context.Context, ref SecretRef, versionID *string) ([]byte, error) {
	out, err := a.api.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{
		SecretId:  aws.String(string(ref)),
		VersionId: versionID,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read secret %q version %q: %w", ref, cmp.Or(aws.ToString(versionID), awsCurrentStage), err)
	}
	if out.SecretBinary != nil {
		return out.SecretBinary, nil
	}
	return []byte(aws.ToString(out.SecretString)), nil
}

func (a *Aws) AddSecretVersion(ctx context.Context, ref SecretRef, payload []byte) error {
	// The SDK does not check this client-side.
	if len(payload) == 0 {
		return errors.New("AWS Secrets Manager does not accept an empty secret value")
	}
	input := &secretsmanager.PutSecretValueInput{SecretId: aws.String(string(ref))}
	if utf8.Valid(payload) {
		input.SecretString = aws.String(string(payload))
	} else {
		input.SecretBinary = payload
	}
	if _, err := a.api.PutSecretValue(ctx, input); err != nil {
		return fmt.Errorf("failed to add secret version: %w", err)
	}
	return nil
}

func (a *Aws) DestroySecretVersion(context.Context, SecretRef, VersionID) error {
	return fmt.Errorf("AWS Secrets Manager cannot destroy a single version: %w", errors.ErrUnsupported)
}
