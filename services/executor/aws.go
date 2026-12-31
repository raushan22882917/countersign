package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	awscreds "github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// AWS uses the machine's own identity (instance role, or the standard AWS
// environment) unless a credentials file is named. That file stays on this
// machine and is never sent to the control server.
type AWS struct {
	account string
	load    func(ctx context.Context, region string) (aws.Config, error)
}

func newAWS(account, credentials string) (*AWS, error) {
	if !regexp.MustCompile(`^[0-9]{12}$`).MatchString(account) {
		return nil, errors.New("account_id must be the 12-digit AWS account number")
	}
	return &AWS{account, func(ctx context.Context, region string) (aws.Config, error) {
		if region == "" {
			region = "us-east-1" // IAM is global
		}
		// One attempt: a retried change could run twice.
		opts := []func(*config.LoadOptions) error{config.WithRegion(region), config.WithRetryMaxAttempts(1)}
		if credentials != "" {
			b, err := os.ReadFile(credentials)
			if err != nil {
				return aws.Config{}, err
			}
			id, secret, ok := strings.Cut(strings.TrimSpace(string(b)), ":")
			if !ok {
				return aws.Config{}, errors.New("the AWS credentials file is damaged")
			}
			opts = append(opts, config.WithCredentialsProvider(awscreds.NewStaticCredentialsProvider(id, secret, "")))
		}
		return config.LoadDefaultConfig(ctx, opts...)
	}}, nil
}

// connect also proves the credential belongs to the account that was approved.
func (a *AWS) connect(ctx context.Context, region string) (aws.Config, error) {
	c, err := a.load(ctx, region)
	if err != nil {
		return c, errors.New("AWS access is not configured on this machine")
	}
	id, err := sts.NewFromConfig(c).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return c, awsError(err, false)
	}
	if aws.ToString(id.Account) != a.account {
		return c, errors.New("the AWS credential belongs to a different account")
	}
	return c, nil
}

// Check proves the credential works and belongs to the configured account.
func (a *AWS) Check(ctx context.Context) error {
	_, err := a.connect(ctx, "")
	return err
}

func awsError(err error, change bool) error {
	// Only a 4xx answer proves that nothing happened.
	var api smithy.APIError
	var res *smithyhttp.ResponseError
	if errors.As(err, &api) && errors.As(err, &res) && res.HTTPStatusCode() >= 400 && res.HTTPStatusCode() < 500 {
		return fmt.Errorf("AWS refused: %s", api.ErrorCode())
	}
	if change {
		return fmt.Errorf("%w: AWS did not confirm the result", errUnknown)
	}
	return errors.New("AWS could not be reached")
}

func (a *AWS) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	c, err := a.connect(ctx, p["region"])
	if err != nil {
		return nil, err
	}
	switch op {
	case "aws.rds.delete_db_instance":
		out, err := rds.NewFromConfig(c).DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{DBInstanceIdentifier: aws.String(p["db_instance_identifier"])})
		if err != nil {
			return nil, awsError(err, false)
		}
		if len(out.DBInstances) != 1 {
			return nil, errors.New("the database was not found")
		}
		d := out.DBInstances[0]
		return map[string]string{
			"Resource ID": aws.ToString(d.DbiResourceId), "Status": aws.ToString(d.DBInstanceStatus),
			"Engine": aws.ToString(d.Engine) + " " + aws.ToString(d.EngineVersion), "Storage": fmt.Sprint(aws.ToInt32(d.AllocatedStorage), " GB"),
			"Deletion protection": map[bool]string{true: "on", false: "off"}[aws.ToBool(d.DeletionProtection)],
		}, nil
	case "aws.s3.delete_bucket":
		cl := s3.NewFromConfig(c)
		own := aws.String(a.account)
		if _, err := cl.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(p["bucket"]), ExpectedBucketOwner: own}); err != nil {
			return nil, awsError(err, false)
		}
		out, err := cl.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: aws.String(p["bucket"]), MaxKeys: aws.Int32(1), ExpectedBucketOwner: own})
		if err != nil {
			return nil, awsError(err, false)
		}
		if len(out.Versions)+len(out.DeleteMarkers) > 0 {
			return nil, errors.New("the bucket is not empty")
		}
		v, err := cl.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: aws.String(p["bucket"]), ExpectedBucketOwner: own})
		if err != nil {
			return nil, awsError(err, false)
		}
		ver := "off"
		if v.Status == s3types.BucketVersioningStatusEnabled {
			ver = "on"
		}
		return map[string]string{"Contents": "empty", "Versioning": ver}, nil
	case "aws.iam.attach_role_policy":
		cl := iam.NewFromConfig(c)
		role, err := cl.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(p["role_name"])})
		if err != nil {
			return nil, awsError(err, false)
		}
		pol, err := cl.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: aws.String(p["policy_arn"])})
		if err != nil {
			return nil, awsError(err, false)
		}
		return map[string]string{"Role ID": aws.ToString(role.Role.RoleId), "Policy": aws.ToString(pol.Policy.PolicyName), "Policy version": aws.ToString(pol.Policy.DefaultVersionId)}, nil
	}
	return nil, errors.New("operation not supported")
}

func (a *AWS) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	c, err := a.connect(ctx, p["region"])
	if err != nil {
		return "", err
	}
	switch op {
	case "aws.rds.delete_db_instance":
		_, err = rds.NewFromConfig(c).DeleteDBInstance(ctx, &rds.DeleteDBInstanceInput{DBInstanceIdentifier: aws.String(p["db_instance_identifier"]),
			SkipFinalSnapshot: aws.Bool(false), FinalDBSnapshotIdentifier: aws.String(p["final_snapshot_identifier"])})
		if err != nil {
			return "", awsError(err, true)
		}
		return "Deletion started; AWS is taking the final snapshot", nil
	case "aws.s3.delete_bucket":
		_, err = s3.NewFromConfig(c).DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(p["bucket"]), ExpectedBucketOwner: aws.String(a.account)})
		if err != nil {
			return "", awsError(err, true)
		}
		return "Bucket deleted", nil
	case "aws.iam.attach_role_policy":
		_, err = iam.NewFromConfig(c).AttachRolePolicy(ctx, &iam.AttachRolePolicyInput{RoleName: aws.String(p["role_name"]), PolicyArn: aws.String(p["policy_arn"])})
		if err != nil {
			return "", awsError(err, true)
		}
		return "Policy attached", nil
	}
	return "", errors.New("operation not supported")
}
