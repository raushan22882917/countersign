package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	awscreds "github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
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
	case "aws.ec2.stop_instance", "aws.ec2.terminate_instance":
		return a.server(ctx, ec2.NewFromConfig(c), p["instance_id"], op == "aws.ec2.terminate_instance")
	case "aws.ec2.open_port":
		out, err := ec2.NewFromConfig(c).DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{GroupIds: []string{p["group_id"]}})
		if err != nil {
			return nil, awsError(err, false)
		}
		if len(out.SecurityGroups) != 1 || aws.ToString(out.SecurityGroups[0].GroupId) != p["group_id"] {
			return nil, errors.New("the security group was not found")
		}
		g := out.SecurityGroups[0]
		who := "only " + p["source"]
		if strings.HasSuffix(p["source"], "/0") {
			who = "anyone on the internet"
		}
		return map[string]string{"Group name": aws.ToString(g.GroupName), "Network": none(aws.ToString(g.VpcId)), "Who gets in": who, "Inbound rules now": fmt.Sprint(len(g.IpPermissions))}, nil
	case "aws.iam.disable_access_key":
		if own, err := c.Credentials.Retrieve(ctx); err != nil || own.AccessKeyID == p["access_key_id"] {
			return nil, errors.New("Worlo signs in with this key, so it cannot turn it off")
		}
		pages := iam.NewListAccessKeysPaginator(iam.NewFromConfig(c), &iam.ListAccessKeysInput{UserName: aws.String(p["user_name"])})
		for pages.HasMorePages() {
			page, err := pages.NextPage(ctx)
			if err != nil {
				return nil, awsError(err, false)
			}
			for _, k := range page.AccessKeyMetadata {
				if aws.ToString(k.AccessKeyId) != p["access_key_id"] {
					continue
				}
				if k.Status != iamtypes.StatusTypeActive {
					return nil, errors.New("the access key is already off")
				}
				return map[string]string{"User": aws.ToString(k.UserName), "Status": string(k.Status), "Created": aws.ToTime(k.CreateDate).UTC().Format("2006-01-02 15:04:05")}, nil
			}
		}
		return nil, errors.New("this user has no such access key")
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
	case "aws.ec2.stop_instance":
		out, err := ec2.NewFromConfig(c).StopInstances(ctx, &ec2.StopInstancesInput{InstanceIds: []string{p["instance_id"]}})
		if err != nil {
			return "", awsError(err, true)
		}
		return "AWS is stopping the server", changing(out.StoppingInstances, p["instance_id"])
	case "aws.ec2.terminate_instance":
		out, err := ec2.NewFromConfig(c).TerminateInstances(ctx, &ec2.TerminateInstancesInput{InstanceIds: []string{p["instance_id"]}})
		if err != nil {
			return "", awsError(err, true)
		}
		return "AWS is deleting the server", changing(out.TerminatingInstances, p["instance_id"])
	case "aws.ec2.open_port":
		port, err := strconv.ParseInt(p["port"], 10, 32)
		if err != nil {
			return "", errors.New("the port is not valid")
		}
		out, err := ec2.NewFromConfig(c).AuthorizeSecurityGroupIngress(ctx, &ec2.AuthorizeSecurityGroupIngressInput{GroupId: aws.String(p["group_id"]), IpPermissions: []ec2types.IpPermission{{
			IpProtocol: aws.String(p["protocol"]), FromPort: aws.Int32(int32(port)), ToPort: aws.Int32(int32(port)), IpRanges: []ec2types.IpRange{{CidrIp: aws.String(p["source"]), Description: aws.String("Approved in Worlo")}}}}})
		if err != nil {
			return "", awsError(err, true)
		}
		if !aws.ToBool(out.Return) {
			return "", fmt.Errorf("%w: AWS did not confirm the result", errUnknown)
		}
		return "Port opened", nil
	case "aws.iam.disable_access_key":
		if own, err := c.Credentials.Retrieve(ctx); err != nil || own.AccessKeyID == p["access_key_id"] {
			return "", errors.New("Worlo signs in with this key, so it cannot turn it off")
		}
		if _, err = iam.NewFromConfig(c).UpdateAccessKey(ctx, &iam.UpdateAccessKeyInput{UserName: aws.String(p["user_name"]), AccessKeyId: aws.String(p["access_key_id"]), Status: iamtypes.StatusTypeInactive}); err != nil {
			return "", awsError(err, true)
		}
		return "Access key turned off", nil
	}
	return "", errors.New("operation not supported")
}

// server reads one EC2 server. Its state is among the facts, so an approval no
// longer counts once the server has stopped, started or gone.
func (a *AWS) server(ctx context.Context, cl *ec2.Client, id string, remove bool) (map[string]string, error) {
	out, err := cl.DescribeInstances(ctx, &ec2.DescribeInstancesInput{InstanceIds: []string{id}})
	if err != nil {
		return nil, awsError(err, false)
	}
	if len(out.Reservations) != 1 || len(out.Reservations[0].Instances) != 1 || aws.ToString(out.Reservations[0].Instances[0].InstanceId) != id {
		return nil, errors.New("the server was not found")
	}
	i := out.Reservations[0].Instances[0]
	if i.State == nil {
		return nil, errors.New("AWS did not say whether the server is running")
	}
	name := "none"
	for _, t := range i.Tags {
		if aws.ToString(t.Key) == "Name" {
			name = none(aws.ToString(t.Value))
		}
	}
	f := map[string]string{"Name": name, "State": string(i.State.Name), "Size": string(i.InstanceType), "Private address": none(aws.ToString(i.PrivateIpAddress)), "Started": aws.ToTime(i.LaunchTime).UTC().Format("2006-01-02 15:04:05")}
	if !remove {
		if i.State.Name != ec2types.InstanceStateNameRunning {
			return nil, errors.New("the server is not running")
		}
		return f, nil
	}
	if i.State.Name == ec2types.InstanceStateNameTerminated || i.State.Name == ec2types.InstanceStateNameShuttingDown {
		return nil, errors.New("the server is already being deleted")
	}
	lock, err := cl.DescribeInstanceAttribute(ctx, &ec2.DescribeInstanceAttributeInput{InstanceId: aws.String(id), Attribute: ec2types.InstanceAttributeNameDisableApiTermination})
	if err != nil {
		return nil, awsError(err, false)
	}
	if lock.DisableApiTermination == nil || aws.ToBool(lock.DisableApiTermination.Value) {
		return nil, errors.New("termination protection is on for this server")
	}
	gone, kept := []string{}, []string{}
	for _, d := range i.BlockDeviceMappings {
		if d.Ebs != nil && aws.ToBool(d.Ebs.DeleteOnTermination) {
			gone = append(gone, aws.ToString(d.Ebs.VolumeId))
		} else if d.Ebs != nil {
			kept = append(kept, aws.ToString(d.Ebs.VolumeId))
		}
	}
	f["Disks deleted with it"], f["Disks kept"] = none(strings.Join(gone, ", ")), none(strings.Join(kept, ", "))
	return f, nil
}

// changing accepts only an answer about the one server that was approved.
func changing(list []ec2types.InstanceStateChange, id string) error {
	if len(list) != 1 || aws.ToString(list[0].InstanceId) != id {
		return fmt.Errorf("%w: AWS did not confirm the result", errUnknown)
	}
	return nil
}
