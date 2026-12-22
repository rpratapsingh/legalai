"""Creates the local storage areas. In AWS, Terraform does this."""

import os

import boto3
from botocore.config import Config

s3 = boto3.client(
    "s3",
    endpoint_url=os.environ["S3_ENDPOINT"],
    region_name=os.environ["S3_REGION"],
    config=Config(s3={"addressing_style": "path"}),
    aws_access_key_id=os.environ["S3_ACCESS_KEY"],
    aws_secret_access_key=os.environ["S3_SECRET_KEY"],
)
have = {b["Name"] for b in s3.list_buckets()["Buckets"]}
for name in (os.environ["S3_QUARANTINE_BUCKET"], os.environ["S3_DOCUMENTS_BUCKET"]):
    if name not in have:
        s3.create_bucket(Bucket=name)
