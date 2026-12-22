# Custom Go JWT Auth over Amazon Cognito

Even though GuessTheElo deploys on AWS (EC2, RDS PostgreSQL, Amplify), we chose custom email/username + password authentication (`bcrypt` + signed JWT) inside the Go backend rather than Amazon Cognito or external OAuth.

## Considered Options

- **Amazon Cognito**: Rejected because configuring User Pools, App Clients, cross-origin flows, and syncing Cognito `sub` claims with unique GuessTheElo usernames in PostgreSQL slows local development and requires live AWS credentials or mock bypasses for automated tests.
- **Third-party OAuth (Google / Lichess)**: Rejected because it still requires a separate onboarding flow for choosing a unique platform username and adds external callback configuration for local Docker and hackathon environments.

## Consequences

- Local development and integration tests run offline inside Docker Compose with zero AWS auth dependencies.
- Password reset and email verification are deferred unless added later via an SMTP/SES integration.
