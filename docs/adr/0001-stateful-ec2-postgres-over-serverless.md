# Stateful Go Rooms on EC2 and RDS PostgreSQL over Serverless AWS

GuessTheElo runs 100-second authoritative round timers, 12-second reconnect grace windows, an in-memory 1v1 matchmaking queue, and real-time WebSocket broadcasts across Rooms. We chose a stateful Go backend on Amazon EC2 backed by Amazon RDS (PostgreSQL) — storing sanitized move lists directly as JSONB — with the React SPA on AWS Amplify, instead of AWS Lambda + API Gateway WebSockets + DynamoDB + S3.

## Considered Options

- **API Gateway WebSockets + AWS Lambda + DynamoDB + S3**: Rejected because stateless functions cannot hold 100-second room actor loops or an in-memory matchmaking queue without orchestrating Step Functions/EventBridge timers and managing a connection-ID registry in DynamoDB, which adds major complexity for a hackathon timeline.
- **DynamoDB for leaderboard and match history**: Rejected because global leaderboards and relational match history queries require maintaining extra Global Secondary Indexes and lack straightforward multi-row ACID transactions for updating both Competitors' Glicko-2 ratings atomically.
- **S3 for sanitized game move lists**: Rejected because sanitized move lists are only ~1–2 KB each and storing them directly in PostgreSQL avoids extra network hops and synchronization work.
