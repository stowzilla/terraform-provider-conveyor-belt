# Terraform Provider Conveyor

A Terraform provider that manages AWS serverless infrastructure from a Ruby routes DSL file. Define your API routes in Ruby, and Conveyor creates Lambda functions, API Gateways, IAM roles, CloudWatch alarms, and custom domain mappings — all with parallel builds and incremental updates.

> **Requires the [Belt gem](https://github.com/stowzilla/belt).** Belt provides the Ruby DSL for defining routes (`routes.rb`) and contracts (`contracts.rb`), plus the `belt routes` and `belt contracts` CLI commands the provider depends on to parse them. You can't use this provider without it.

## Table of Contents

- [Installation](#installation)
- [Quick Start](#quick-start)
- [Provider Configuration](#provider-configuration)
- [Resources](#resources)
  - [conveyor_belt (Recommended)](#conveyor_belt)
  - [conveyor_belt_lambda](#conveyor_belt_lambda)
  - [conveyor_belt_gateway](#conveyor_belt_gateway)
- [Custom Domain Support](#custom-domain-support)
- [Data Sources](#data-sources)
- [Examples](#examples)
- [Pre-commit Hooks](#pre-commit-hooks)
- [Development](#development)
- [Troubleshooting](#troubleshooting)

## Installation

### Prerequisites

- **Ruby** — For parsing route definitions
- **[Belt gem](https://github.com/stowzilla/belt)** — `gem install belt` (provides the `belt routes` CLI)
- **Docker** — For building Lambda packages
- **AWS CLI** — Configured with credentials
- **Terraform 1.0+**

### Install the Provider

The provider is available on the [Terraform Registry](https://registry.terraform.io/providers/stowzilla/conveyor-belt/latest). Just declare it in your Terraform configuration and run `terraform init`:

```hcl
terraform {
  required_providers {
    conveyor-belt = {
      source  = "stowzilla/conveyor-belt"
      version = "~> 0.0"
    }
  }
}
```

### Upgrade

Update the `version` constraint in your configuration, then:

```bash
terraform init -upgrade
```

## Quick Start

### 1. Define Routes (`routes.rb`)

Routes are defined using a Ruby DSL. The `gateway` keyword creates an API Gateway and a default Lambda function. Use `function` to route specific endpoints to a different Lambda.

```ruby
Belt.application.routes.draw do
  gateway :customer, auth: :cognito do
    resources :items, only: [:index], tables: [:inventory, :containers] do
      get '/search', on: :collection
    end
  end

  gateway :ops, auth: :cognito do
    resources :containers
    get "/health"
  end

  gateway :onboarding, auth: :none do
    post '/signup'
    post '/contact'
  end
end
```

The DSL generates JSON routes consumed by the provider (via `belt routes -f json`):

```json
{
  "name": "items_index",
  "verb": "GET",
  "path": "/items",
  "gateway": "customer",
  "lambda": "customer",
  "auth": "cognito",
  "tables": ["inventory", "containers"]
}
```

### Route DSL Keywords

| Keyword | Purpose | Affects Lambda? |
|---------|---------|-----------------|
| `gateway` | Creates an API Gateway + default Lambda | Yes — sets the default Lambda for all routes inside |
| `function` | Routes to a different Lambda | Yes — overrides the gateway's default |
| `namespace` | Adds path prefix + controller module | No — code organization only |
| `scope` | Flexible path/module/auth grouping | No — grouping and shared options only |

**Example combining keywords:**

```ruby
Belt.application.routes.draw do
  gateway :api, auth: :cognito do
    resources :posts                    # → lambda: api, path: /posts

    namespace :admin do
      resources :users                  # → lambda: api, path: /admin/users
    end

    function :worker do
      resources :jobs                   # → lambda: worker, path: /jobs
    end
  end
end
```

### 2. Configure the Provider

```hcl
terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
    conveyor-belt = {
      source  = "stowzilla/conveyor-belt"
      version = "~> 0.0"
    }
  }
}

provider "conveyor-belt" {
  environment            = var.environment
  aws_region             = var.aws_region
  default_lambda_timeout = 30
  default_lambda_memory  = 256
  default_tags = {
    Application = "myapp"
    Environment = var.environment
  }
}
```

### 3. Configure Lambda (`config/lambda/api.yml`)

Lambda configuration lives in YAML files — one per Lambda function, named after the function. This keeps lambda config out of your Terraform files and supports per-environment overrides:

```yaml
# config/lambda/api.yml
# Works like Rails' database.yml — define defaults, override per environment.

default: &default
  timeout: 30
  memory_size: 256

  env_vars:
    COGNITO_USER_POOL_ID: ref(cognito_user_pool_id)   # resolved from lambda_env_refs
    COGNITO_CLIENT_ID: ref(cognito_client_id)

  dynamodb_tables:
    customers:
      permissions: [GetItem, PutItem, UpdateItem, DeleteItem, Query, Scan]
      indexes:
        EmailIndex: [Query]
    orders: [GetItem, PutItem, Query]                  # shorthand for simple cases

dev:
  <<: *default

prod:
  <<: *default
  memory_size: 512
```

### 4. Create the Conveyor Resource

```hcl
resource "conveyor_belt" "main" {
  source            = "${path.module}/config/routes.rb"
  app_name          = "myapp"
  lambda_source_dir = "${path.module}/lambda"

  frontend_urls = [
    "https://app.example.com",
    "https://admin.example.com"
  ]

  cognito_user_pool_arns = [aws_cognito_user_pool.main.arn]

  # Custom domain for unified API access
  custom_domain_name = "api.example.com"

  # Friendly error messages for non-production
  friendly_errors = var.environment != "prod"

  # Per-lambda YAML config from config/lambda/*.yml
  lambda_config_dir = "${path.module}/config/lambda"

  # Dynamic values injected into YAML via ref() syntax
  lambda_env_refs = {
    cognito_user_pool_id = aws_cognito_user_pool.main.id
    cognito_client_id    = aws_cognito_user_pool_client.web.id
  }

  # Shared IAM policies for all Lambdas
  shared_iam_policy_arns = [aws_iam_policy.secrets_access.arn]

  # CloudWatch alarms
  alarm_config = {
    enabled       = true
    sns_topic_arn = aws_sns_topic.alerts.arn
  }
}

output "api_url" {
  value = conveyor_belt.main.custom_domain_url
}
```

### 5. Apply

```bash
terraform init
terraform plan
terraform apply
```

## Provider Configuration

| Attribute | Required | Default | Description |
|-----------|----------|---------|-------------|
| `environment` | Yes | — | Environment name (dev, staging, prod) |
| `aws_region` | Yes | — | AWS region |
| `ruby_version` | No | `"3.4"` | Ruby version for Lambda runtime (`ruby<version>`) and default Docker build image (`public.ecr.aws/sam/build-ruby<version>:latest-x86_64`). Changing it on an existing deployment migrates every function: code is rebuilt with the matching build image and the runtime is updated (requires 0.0.16+) |
| `docker_build_image` | No | — | Override the Docker image used to build Lambda dependencies |
| `default_lambda_timeout` | No | 30 | Default Lambda timeout (seconds) |
| `default_lambda_memory` | No | 128 | Default Lambda memory (MB) |
| `default_tags` | No | `{}` | Tags applied to all resources |
| `docker_build_concurrency` | No | CPU count | Max concurrent Docker builds |

### Upgrading to Ruby 4.0

Set `ruby_version` on the provider and apply:

```hcl
provider "conveyor-belt" {
  environment  = var.environment
  aws_region   = var.aws_region
  ruby_version = "4.0"
}
```

```bash
terraform plan   # lists every Lambda still on ruby3.4 under "Lambdas to UPDATE"
terraform apply  # rebuilds gems with build-ruby4.0, then sets Runtime = ruby4.0
```

During refresh the provider compares each deployed function's runtime with `ruby_version`; any mismatch forces a full update of that function (new code built against `vendor/bundle/ruby/4.0.0`, then `UpdateFunctionConfiguration` with the new runtime). Make sure your Gemfile/Gemfile.lock resolve under Ruby 4.0 first. If you set a custom `docker_build_image`, it must also be a Ruby 4.0 image. Do not run this apply with `-refresh=false`, since drift is detected during refresh. Per-lambda YAML `runtime:` keys are not used; the runtime comes only from `ruby_version`.

## Resources

### conveyor_belt

The primary resource — orchestrates all infrastructure from a Ruby routes DSL file. This is the recommended way to use the provider.

#### How It Works

1. Parses `routes.rb` via `belt routes -f json` to extract routes
2. Builds Lambda packages in Docker (shared gem bundle, built once)
3. Creates one Lambda function per unique `lambda` value
4. Creates one API Gateway per unique `gateway` value
5. Wires Lambda integrations, IAM roles, CloudWatch alarms, and triggers
6. Creates base path mappings when a custom domain is configured
7. On subsequent applies, detects changes via hashes and updates only what changed — in parallel

#### Arguments

| Attribute | Required | Description |
|-----------|----------|-------------|
| `source` | Yes | Path to `routes.rb` |
| `app_name` | Yes | Application name for resource naming |
| `lambda_source_dir` | Yes | Directory containing Lambda source files |
| `frontend_urls` | Yes | Frontend URLs for CORS configuration |
| `cognito_user_pool_arns` | No | Cognito User Pool ARNs for authentication |
| `custom_domain_name` | No | Custom domain for unified API access (e.g., `api.example.com`) |
| `friendly_errors` | No | Enable detailed error messages for routing errors (recommended for non-prod) |
| `schema_source` | No | Path to contracts file (auto-detects `contracts.rb`) |
| `lambda_config_dir` | No | Directory for per-lambda YAML config files (database.yml style) |
| `lambda_env_refs` | No | Map of reference names to Terraform-resolved values for YAML `ref()` syntax |
| `shared_iam_policy_arns` | No | IAM policy ARNs attached to all Lambdas |
| `lambda_layer_arns` | No | Lambda Layer ARNs for all functions |
| `lambda_shared_dirs` | No | Shared directories (default: `models`, `lib`, `helpers`, `templates`) |
| `read_only_tables` | No | DynamoDB tables with read access for all Lambdas |
| `read_write_tables` | No | DynamoDB tables with read/write access for all Lambdas |
| `lambda_config` | No | Per-lambda HCL configuration overrides (merged with YAML, HCL wins) |
| `alarm_config` | No | CloudWatch alarm configuration (see below) |
| `throttle` | No | Stage-level default throttle for every gateway: `{ rate = <req/s>, burst = <n> }` (see Throttling) |
| `waf_web_acl_arn` | No | REGIONAL WAFv2 web ACL ARN associated with every gateway stage (see Throttling) |

#### YAML Lambda Configuration

The preferred way to configure lambdas is via YAML files in `config/lambda/` — one file per Lambda function, named after it. Create `config/lambda/<name>.yml`:

```yaml
# config/lambda/api.yml
# Works like Rails' database.yml — define defaults, override per environment.

default: &default
  timeout: 30
  memory_size: 256
  reserved_concurrency: 20      # PutFunctionConcurrency; omit for no reservation (0 disables the function)
  ephemeral_storage: 1024       # /tmp in MB, 512–10240 (default 512)
  throttle:                     # API Gateway limit for every route this Lambda serves
    rate: 10                    # steady-state requests/second (fractional OK)
    burst: 20                   # token bucket size

  env_vars:
    COGNITO_USER_POOL_ID: ref(cognito_user_pool_id)   # resolved from lambda_env_refs
    COGNITO_CLIENT_ID: ref(cognito_client_id)

  dynamodb_tables:
    users: [GetItem, PutItem, UpdateItem, Query]       # shorthand permissions
    sessions:
      permissions: [Query, DeleteItem]
      indexes:
        UserIndex: [Query]

  s3_buckets:
    images: [PutObject, GetObject]

  sns_triggers:
    - topic_arn: ref(bounces_topic_arn)
  sqs_triggers:
    - queue_arn: ref(jobs_queue_arn)
      batch_size: 10
      maximum_batching_window_in_seconds: 1
      maximum_concurrency: 10
      report_batch_item_failures: true

dev:
  <<: *default

prod:
  <<: *default
  memory_size: 512
```

Wire it up in Terraform:

```hcl
resource "conveyor_belt" "main" {
  lambda_config_dir = "${path.module}/config/lambda"

  # Dynamic values injected into YAML via ref() syntax
  lambda_env_refs = {
    cognito_user_pool_id = aws_cognito_user_pool.main.id
    cognito_client_id    = aws_cognito_user_pool_client.web.id
    bounces_topic_arn    = aws_sns_topic.bounces.arn
    jobs_queue_arn       = aws_sqs_queue.jobs.arn
  }
}
```

Use `belt lambda-config -e dev` to preview the merged config for any environment, and `belt lambda-config -f terraform` to see the Terraform-ready output.

#### Throttling and WAF

Without configuration a public route runs at the account default (10,000 req/s, 5,000 burst). Three knobs, all reconciled on the gateway's stage after each deployment:

```hcl
resource "conveyor_belt" "main" {
  # Stage-level default for every gateway ("*/*" method settings)
  throttle = {
    rate  = 100
    burst = 200
  }

  # One line instead of an aws_wafv2_web_acl_association per gateway
  waf_web_acl_arn = aws_wafv2_web_acl.chat.arn
}
```

```yaml
# config/lambda/connect.yml — applies to every route served by the connect Lambda
default: &default
  throttle:
    rate: 2
    burst: 5
```

Precedence per route: a route-level `throttle` from the routes JSON (when your Belt version emits one) → the serving Lambda's `throttle:` → the stage `throttle` → account default. Method-level overrides the provider no longer finds in config are removed from the stage, so the stage is always exactly what the config says. Values are validated at plan time (`rate > 0`, `burst > 0`; `reserved_concurrency >= 0`; `ephemeral_storage` 512–10240) rather than silently dropped. Throttle and WAF changes are part of the gateway hash and show up under "Gateways to UPDATE".

Removing `waf_web_acl_arn` detaches the ACL the provider attached; an ACL attached by other means (for example an `aws_wafv2_web_acl_association` in your own module) is never touched. API Gateway throttling is approximate — expect a few requests either side of the limit. Throttled clients get a `429` with `{"error":"Too Many Requests", ...}` (the `THROTTLED` and `QUOTA_EXCEEDED` gateway responses carry CORS headers like every other error).

Reserved concurrency needs headroom: AWS keeps 100 unreserved executions per account, so on an account with a small concurrency limit (`aws lambda get-account-settings`) `PutFunctionConcurrency` is rejected and the apply fails with that message instead of deploying the route without its cap.

#### CORS with several `frontend_urls`

Real responses echo the matching origin from the Lambda runtime. The mock `OPTIONS` preflight does the same via a VTL response template (`$context.responseOverride`) with the first URL as the static fallback. Gateway error responses (401/403/404/429/5xx, produced before any integration runs) cannot evaluate a template against the request, so with several URLs they map `Access-Control-Allow-Origin` from the request's `Origin` header — functionally what `*` gave before, since those responses never carry `Access-Control-Allow-Credentials`, but without advertising a wildcard. Single-URL apps always get the exact URL.

#### Partial Configs (Shared YAML)

Share configuration between a subset of lambdas using underscore-prefixed partials:

```yaml
# config/lambda/_worker_defaults.yml
default:
  timeout: 900
  memory_size: 1024
  ephemeral_storage: 2048
```

```yaml
# config/lambda/background.yml
includes: [_worker_defaults]
default:
  env_vars:
    JOB_TYPE: batch
```

Priority: `shared.yml` < partials (in order) < lambda file.

#### lambda_config (HCL override)

For cases where lambda config needs Terraform expression interpolation (module outputs, computed ARNs), use the HCL `lambda_config` block. YAML and HCL merge — HCL wins on conflicts.

A map of lambda names to configuration objects. The special key `shared` applies to all Lambdas.

```hcl
lambda_config = {
  shared = {
    env_vars = { LOG_LEVEL = "info" }
  }

  my_lambda = {
    env_vars    = { KEY = "value" }
    timeout     = 30
    memory_size = 256
    runtime     = "ruby3.4"

    # DynamoDB access
    dynamodb_tables = [
      { name = "table_name", access = "read_only" },
      { name = "table_name", access = "read_write" }
    ]

    # S3 access
    s3_buckets = [
      { name = "bucket_name", access = "read_write" }
    ]

    # SES email sending
    ses_emails = [
      { identity = "noreply@example.com" }
    ]

    # Event triggers (fully managed lifecycle — see Trigger Lifecycle below)
    sns_triggers = [
      { topic_arn = "arn:aws:sns:..." }
    ]
    sqs_triggers = [
      { queue_arn = "arn:aws:sqs:...", batch_size = 10 }
    ]

    # Per-lambda IAM policies
    iam_policy_arns = [
      "arn:aws:iam::123456789:policy/my-policy"
    ]
  }
}

```hcl
alarm_config = {
  enabled       = true
  sns_topic_arn = "arn:aws:sns:..."

  # Default thresholds
  error_threshold      = 1
  duration_threshold   = 5000   # milliseconds
  throttle_threshold   = 1
  invocation_threshold = 1000

  # Per-lambda overrides
  lambda_overrides = {
    my_lambda = {
      error_threshold    = 5
      duration_threshold = 10000
    }
  }
}
```

#### Computed Attributes

| Attribute | Description |
|-----------|-------------|
| `lambda_functions` | Map of lambda name → Lambda ARN |
| `gateway_ids` | Map of gateway name → API Gateway ID |
| `gateway_urls` | Map of gateway name → invoke URL |
| `routes_hash` | Hash of routes for change detection |
| `lambda_hashes` | Map of lambda name → source/config hash |
| `gateway_hashes` | Map of gateway name → routes hash |
| `base_path_mappings` | Map of gateway name → base path (when custom domain is set) |
| `custom_domain_url` | Base URL for custom domain (e.g., `https://api.example.com`) |
| `model_hashes` | Map of gateway name → model definition hash |

#### Parallel Updates & Build Optimization

When you modify source files or configuration:

1. Separate source and config hashes detect what actually changed
2. Config-only changes (env vars, timeout, IAM) skip Docker builds entirely
3. Source changes trigger a single shared gem bundle build, then per-Lambda packaging in parallel
4. Lambda functions update concurrently (respecting `docker_build_concurrency`)
5. API Gateway routes update only if routes changed
6. IAM reconciliation runs in parallel across all Lambda roles
7. If one Lambda update fails, others continue — all failures are reported

#### Path Gem Support

When your `Gemfile.lock` has `PATH` sources (local gems in development), the provider automatically:

1. Runs `gem build` for each path gem into the Docker context
2. Rewrites the build Gemfile to use version pins
3. Includes the built gems in the Lambda package

This means you can develop with `path:` gems locally and deploy without changing your Gemfile.

#### Standalone Lambdas

Define Lambdas in `lambda_config` that don't have API routes — useful for event-driven workers:

```hcl
lambda_config = {
  background_worker = {
    timeout     = 300
    memory_size = 1024
    sqs_triggers = [
      { queue_arn = aws_sqs_queue.jobs.arn, batch_size = 10 }
    ]
  }
}
```

#### Trigger Lifecycle Management

SNS and SQS triggers are fully managed. On every apply, and whenever you modify
`sns_triggers` or `sqs_triggers`, the provider automatically:

- Creates new triggers when added (including recreating a mapping that went missing)
- Updates existing triggers when settings change (e.g., `batch_size`)
- Deletes triggers when removed from configuration
- Cleans up orphaned triggers found in AWS but not in config
- Operations are idempotent with exponential backoff retry
- Individual trigger failures don't block other triggers

See [docs/TRIGGER_LIFECYCLE.md](docs/TRIGGER_LIFECYCLE.md) for details.

#### Friendly Error Messages

When `friendly_errors = true`, API Gateway returns detailed error responses for routing errors instead of generic messages:

```json
{
  "error": "Route Not Found",
  "message": "The API route you are trying to access does not exist.",
  "path": "/api/customers",
  "method": "POST",
  "environment": "uat",
  "hint": "Run 'belt routes' to see all available routes"
}
```

Recommended for dev/uat/staging. Disable in production for security.

#### IAM Reconciliation

The provider reconciles IAM state on every apply:

- Shared policies (`shared_iam_policy_arns`) are attached/detached across all Lambda roles
- Per-lambda policies (`iam_policy_arns` in lambda_config) are attached to individual roles when the Lambda is created and re-attached on every apply; they are never detached as "stale" by shared-policy reconciliation
- Missing policies are detected as drift: on every refresh the provider lists each role's attached managed policies and, if a shared or per-lambda policy ARN is absent, marks that Lambda for update so the next apply re-attaches it (no config change required)
- Orphaned IAM roles from previous provider versions are discovered and cleaned up
- Stale policies are detached by querying AWS directly (not relying on Terraform state)

---

### conveyor_belt_lambda

Manages a single Lambda function with its IAM role, CloudWatch log group, and alarms. Use this for fine-grained control over individual Lambda functions.

#### Arguments

| Attribute | Required | Description |
|-----------|----------|-------------|
| `name` | Yes | Lambda name (without app/env prefix) |
| `app_name` | Yes | Application name for resource naming |
| `source_dir` | Yes | Directory containing Lambda source files |
| `shared_dirs` | No | Shared directories to include (default: `models`, `lib`, `helpers`, `templates`) |
| `env_vars` | No | Environment variables map |
| `timeout` | No | Timeout in seconds (uses provider default if not set) |
| `memory` | No | Memory in MB (uses provider default if not set) |
| `layer_arns` | No | Lambda Layer ARNs to attach |
| `tables` | No | DynamoDB table names for IAM permissions |
| `iam_policy_arns` | No | Additional IAM policy ARNs to attach |
| `tags` | No | Resource tags (merged with provider defaults) |

#### Computed Attributes

| Attribute | Description |
|-----------|-------------|
| `arn` | Lambda function ARN |
| `function_name` | Full Lambda function name |
| `role_arn` | IAM execution role ARN |
| `source_hash` | Hash of source code |
| `config_hash` | Hash of configuration |

#### Example

```hcl
resource "conveyor_belt_lambda" "payment" {
  name       = "payment"
  app_name   = "myapp"
  source_dir = "${path.module}/../lambda"

  timeout = 30
  memory  = 512

  env_vars = {
    STRIPE_SECRET_NAME = aws_secretsmanager_secret.stripe.name
  }

  tables = ["orders", "payments"]

  iam_policy_arns = [
    aws_iam_policy.secrets_access.arn
  ]
}
```

---

### conveyor_belt_gateway

Manages a single API Gateway REST API with routes, methods, integrations, CORS, and Cognito authorizers.

#### Arguments

| Attribute | Required | Description |
|-----------|----------|-------------|
| `name` | Yes | Gateway name (without app/env prefix) |
| `app_name` | Yes | Application name for resource naming |
| `routes` | Yes | List of route configurations (see below) |
| `frontend_urls` | Yes | Frontend URLs for CORS |
| `cognito_user_pool_arns` | No | Cognito User Pool ARNs for auth |
| `tags` | No | Resource tags |

#### Route Configuration

| Attribute | Required | Description |
|-----------|----------|-------------|
| `name` | Yes | Route identifier |
| `verb` | Yes | HTTP method (`GET`, `POST`, `PUT`, `DELETE`, `PATCH`) |
| `path` | Yes | API path (e.g., `/users/{id}`) |
| `lambda_arn` | Yes | ARN of Lambda to invoke |
| `auth` | No | Auth type: `none`, `cognito`, `iam` (default: `none`) |

#### Computed Attributes

| Attribute | Description |
|-----------|-------------|
| `api_id` | API Gateway REST API ID |
| `invoke_url` | API Gateway invoke URL |
| `routes_hash` | Hash of routes for change detection |

#### Example

```hcl
resource "conveyor_belt_gateway" "public_api" {
  name     = "public"
  app_name = "myapp"

  frontend_urls = ["https://app.example.com"]

  routes = [
    {
      name       = "health"
      verb       = "GET"
      path       = "/health"
      lambda_arn = conveyor_belt_lambda.health.arn
      auth       = "none"
    }
  ]
}
```

## Custom Domain Support

When `custom_domain_name` is set, Conveyor creates base path mappings to route traffic from your domain to the appropriate API Gateways based on the first path segment:

```
https://api.example.com/ops/containers    → ops gateway    → /containers
https://api.example.com/customer/profile  → customer gateway → /profile
https://api.example.com/onboarding/signup → onboarding gateway → /signup
```

### Prerequisites

Before using `custom_domain_name`, create the custom domain in AWS:

1. ACM certificate for your domain
2. API Gateway custom domain name resource
3. Route 53 alias record pointing to the custom domain

See [docs/CUSTOM_DOMAIN_SETUP.md](docs/CUSTOM_DOMAIN_SETUP.md) for complete Terraform code.

### Configuration

```hcl
resource "conveyor_belt" "main" {
  # ...
  custom_domain_name = "api.example.com"
}

output "api_base_url" {
  value = conveyor_belt.main.custom_domain_url
  # => "https://api.example.com"
}

output "mappings" {
  value = conveyor_belt.main.base_path_mappings
  # => { "ops" = "/ops", "customer" = "/customer" }
}
```

### Path Handling

The gateway name is stripped from the path before routing to API Gateway:

| Request Path | Gateway | API Gateway Receives |
|--------------|---------|---------------------|
| `/ops/containers` | ops | `/containers` |
| `/ops/containers/{id}` | ops | `/containers/{id}` |
| `/ops` | ops | `/` |

## Data Sources

### conveyor_belt_routes

Parses route definitions from a Ruby DSL file without creating any resources.

```hcl
data "conveyor_belt_routes" "main" {
  source = "${path.module}/../routes.rb"
}

output "routes" {
  value = data.conveyor_belt_routes.main.routes
}
```

## Examples

See the [examples](./examples) directory:

- [Basic](./examples/basic) — Simple `conveyor_belt_lambda` + `conveyor_belt_gateway` setup
- [With Cognito](./examples/with-cognito) — Authentication with Cognito across multiple gateways
- [With Triggers](./examples/with-triggers) — Event-driven architecture with SNS and SQS triggers

## Pre-commit Hooks

Conveyor Belt provides [pre-commit](https://pre-commit.com/) hooks you can use in your infrastructure projects to validate routes, check Lambda syntax, prevent committing generated files, and **run Checkov security scans** against your configuration.

### Setup

```yaml
# .pre-commit-config.yaml in your infrastructure project
repos:
  - repo: https://github.com/stowzilla/terraform-provider-conveyor-belt
    rev: v0.23.0
    hooks:
      - id: conveyor-belt-routes-validate
      - id: conveyor-belt-no-generated-files
      - id: conveyor-belt-lambda-syntax
      - id: conveyor-belt-checkov
```

```bash
pre-commit install
```

### Available Hooks

| Hook | Description | Requires |
|------|-------------|----------|
| `conveyor-belt-routes-validate` | Validates `routes.tf.rb` and `schema.tf.rb` using `belt routes` | `belt` CLI |
| `conveyor-belt-no-generated-files` | Blocks committing `.conveyor-belt/` artifacts | — |
| `conveyor-belt-lambda-syntax` | Checks Ruby syntax in Lambda source files | `ruby` |
| `conveyor-belt-checkov` | Runs Checkov with custom policies for Conveyor Belt security | `checkov` |

### Checkov Security Policies

The `conveyor-belt-checkov` hook ships with custom policies that validate your infrastructure conforms to security best practices:

| Policy | What It Checks |
|--------|---------------|
| `CKV_CONVEYOR_1` | CloudWatch alarms are enabled |
| `CKV_CONVEYOR_2` | `friendly_errors` is disabled (prevents info leakage) |
| `CKV_CONVEYOR_3` | Cognito authentication is configured |
| `CKV_CONVEYOR_4` | Alarm SNS topic is configured |
| `CKV_CONVEYOR_5` | Lambda timeout within bounds |
| `CKV_CONVEYOR_6` | Shared IAM policies are defined |
| `CKV_CONVEYOR_7` | DynamoDB deletion protection enabled |
| `CKV_CONVEYOR_8` | DynamoDB point-in-time recovery enabled |
| `CKV_CONVEYOR_9` | S3 bucket versioning enabled |
| `CKV_CONVEYOR_10` | S3 buckets block public access |
| `CKV_CONVEYOR_11` | Lambda memory within cost-effective bounds |
| `CKV_CONVEYOR_12` | SQS queues have dead-letter queues configured |
| `CKV_CONVEYOR_13` | SQS queues have encryption enabled |
| `CKV_CONVEYOR_14` | SNS topics have encryption enabled |

You can also write your own custom policies — see [docs/PRE_COMMIT_HOOKS.md](docs/PRE_COMMIT_HOOKS.md) for details.

See [docs/PRE_COMMIT_HOOKS.md](docs/PRE_COMMIT_HOOKS.md) for full setup guide, combining with Terraform/Checkov hooks, CI integration, and customization options.

## Development

### Setup Pre-commit Hooks

This project uses [pre-commit](https://pre-commit.com/) to run code quality checks before commits.

```bash
# Install pre-commit (if not already installed)
brew install pre-commit  # macOS
# or: pip install pre-commit

# Install the git hooks
pre-commit install
pre-commit install --hook-type pre-push
```

The hooks run:
- **On commit:** formatting (gofmt), static analysis (go vet), build verification
- **On push:** all of the above plus tests

To run all hooks manually:

```bash
pre-commit run --all-files
```

> **Note:** Some integration tests require AWS credentials. Tests without credentials will fail — CI handles full test coverage.

### Build from Source

```bash
go build -o bin/terraform-provider-conveyor-belt ./cmd/terraform-provider-conveyor-belt
```

### Test Local Changes

Use Terraform's `dev_overrides` to point Terraform at your locally-built binary. Add this to `~/.terraformrc`:

```hcl
provider_installation {
  dev_overrides {
    "stowzilla/conveyor-belt" = "/path/to/terraform-provider-conveyor-belt/bin"
  }
  direct {}
}
```

Then run Terraform as normal — no `terraform init` required when using dev_overrides:

```bash
terraform plan
terraform apply
```

> **Note:** Remove or comment out the `dev_overrides` block when you want to use the published registry version again.

### Debug Logging

```bash
TF_LOG=INFO terraform apply
TF_LOG=DEBUG terraform apply 2>&1 | grep CONVEYOR
```

## Troubleshooting

### Provider Not Found

Ensure your `required_providers` block has the correct source and run `terraform init`:

```hcl
conveyor-belt = {
  source  = "stowzilla/conveyor-belt"
  version = "~> 0.0"
}
```

### Import Existing Resources

```bash
terraform import conveyor_belt.main myapp-prod
terraform import conveyor_belt_lambda.customer myapp-prod-customer
terraform import conveyor_belt_gateway.api abc123xyz
```

### Every plan wants to rebuild every Lambda

Before 0.0.20 any `Gemfile.lock` with a `PATH remote:` (a sibling gem checkout, or a monorepo root such as `../..`) made every plan "1 to change" and every apply a full Docker rebuild. Since 0.0.20 PATH remotes are hashed at plan time with a walker that honors the remote's root `.gitignore` and always skips dot-directories plus `tmp`, `log`, `node_modules`, `vendor`, `coverage`, `spec`, `test`, `pkg`, `doc`. If a clean tree still plans a change, something outside those rules is being written between runs — check `git status --ignored` in the PATH remote and add the path to its `.gitignore`.

### OPTIONS 500 Errors

See [docs/TROUBLESHOOTING_OPTIONS_500.md](docs/TROUBLESHOOTING_OPTIONS_500.md) for diagnosis and manual fix commands.

## License

MIT
