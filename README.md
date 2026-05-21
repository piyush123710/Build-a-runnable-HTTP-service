# Source Asia - Backend Assignment

A high-performance, concurrent-safe Go HTTP service containing a rate-limited API and an optimized product catalog with media management. Built with Go standard-library routers (Go 1.22+ native routing) and structured in-memory stores.

---

## Architecture & Design Decisions

### Part 1: Rate-Limited API

#### Rate Limiting Choice: Sliding Window Log (Rolling 1-Minute Window)
- **Algorithm**: We implemented a **Sliding Window Log** algorithm. For each `user_id`, we store a slice of timestamps for accepted requests and a separate slice of timestamps for rejected requests. 
- **Mechanism**: Every time a request comes in, timestamps older than 1 minute are discarded. If the number of remaining accepted timestamps is less than 5, the request is accepted, and the current timestamp is logged. Otherwise, the request is rejected with `429 Too Many Requests`.
- **Why this choice?**: Unlike a Fixed Window algorithm which suffers from "bursting" at window boundaries (allowing up to 2x the limit at the boundary), a Sliding Window Log ensures that at *any given second*, a user can never have more than 5 accepted requests in the preceding 60 seconds.

#### Success Response Choice: `201 Created`
- We chose `201 Created` for successful POST requests on `/request` (rather than `200 OK`) because accepting a payload for subsequent processing acts as the creation of a transactional transaction event in-memory.

#### Concurrency Safety
- High-concurrency operations on shared state (e.g. rate-limit windows) are guarded by a `sync.Mutex` on the store. Parallel calls for the same `user_id` are processed sequentially, ensuring that the rolling window never exceeds 5 accepted requests under race conditions. This is verified by our automated test suite (`TestRateLimiter_Concurrency`).

---

### Part 2: Product Catalog with Media

#### Optimized Memory Storage Model
To fulfill the requirement that `GET /products` stays fast and does not load/serialize large lists of URLs, we designed a split data model:
1. **`ProductMetadata`**: Contains core attributes (`id`, `name`, `sku`, `created_at`) along with computed counts (`image_count`, `video_count`) and a single `thumbnail_url`.
2. **`ProductMedia`**: Stored separately in an independent map keyed by `product_id`. This structure holds the full slice arrays of `image_urls` and `video_urls`.

- When listing products (`GET /products`), the server only retrieves and serializes the `ProductMetadata` slice, ensuring minimal memory footprint and high serialization speeds.
- When retrieving details (`GET /products/{id}`), the server queries both maps by `ID` and merges them into a `ProductDetail`.

#### Production Database Transition (PostgreSQL + CDN)
If we were to migrate this in-memory catalog to production using **PostgreSQL** and a **CDN**:

1. **Schema Design**:
   ```sql
   CREATE TABLE products (
       id VARCHAR(64) PRIMARY KEY,
       name VARCHAR(255) NOT NULL,
       sku VARCHAR(100) UNIQUE NOT NULL,
       created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
   );

   CREATE TABLE product_media (
       id SERIAL PRIMARY KEY,
       product_id VARCHAR(64) REFERENCES products(id) ON DELETE CASCADE,
       url VARCHAR(2048) NOT NULL,
       media_type VARCHAR(10) CHECK (media_type IN ('image', 'video')),
       created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
   );
   
   CREATE INDEX idx_product_media_product_id ON product_media(product_id);
   ```

2. **Querying Strategy (List vs Detail)**:
   - **List Query**: Instead of doing a heavy JOIN that pulls all URLs, we query the `products` table and calculate aggregate counts and the first image thumbnail in a single query:
     ```sql
     SELECT 
         p.id, p.name, p.sku, p.created_at,
         (SELECT url FROM product_media WHERE product_id = p.id AND media_type = 'image' ORDER BY id LIMIT 1) AS thumbnail_url,
         COUNT(CASE WHEN pm.media_type = 'image' THEN 1 END) AS image_count,
         COUNT(CASE WHEN pm.media_type = 'video' THEN 1 END) AS video_count
     FROM products p
     LEFT JOIN product_media pm ON p.id = pm.product_id
     GROUP BY p.id
     ORDER BY p.created_at DESC
     LIMIT $1 OFFSET $2;
     ```
   - **Detail Query**: Run a simple lookup on `products` and a separate indexed query on `product_media` to fetch all URL string arrays, then merge them in the API handler.

3. **CDN Integration**:
   - Clients should not submit external media URLs directly to the backend database.
   - Instead, the client would request a **pre-signed S3 upload URL** from the backend. The client then uploads the image/video binary directly to the S3 bucket.
   - S3 triggers an event or the client notifies the backend of a successful upload. The backend registers the final, cached **CDN URL** (e.g. `https://cdn.example.com/products/{id}/image.jpg`) which points to a CDN distribution (like CloudFront or Cloudflare) sitting in front of the S3 bucket.

---

## API Schemas

### GET /stats
Returns rate-limiting statistics per user (active in current window) and global aggregates.
- **Accepted Current Window**: Count of accepted requests within the sliding window `[now - 1m, now]`.
- **Rejected Current Window**: Count of blocked requests within `[now - 1m, now]`.
- **Rejected Cumulative**: Lifetime count of rejected requests since server startup.

```json
{
  "users": {
    "user_123": {
      "accepted_current_window": 3,
      "rejected_current_window": 1,
      "rejected_cumulative": 10
    }
  },
  "global": {
    "total_accepted_current_window": 3,
    "total_rejected_current_window": 1,
    "total_rejected_cumulative": 10
  }
}
```

### GET /products
List view response schema (optimized). Does not return the full arrays of URLs.
```json
{
  "products": [
    {
      "id": "prod_1f5e82a3c9b7",
      "name": "Mechanical Keyboard",
      "sku": "KEY-MX-01",
      "image_count": 2,
      "video_count": 1,
      "thumbnail_url": "https://cdn.example.com/products/kbd-1.jpg",
      "created_at": "2026-05-21T14:30:00Z"
    }
  ],
  "pagination": {
    "limit": 20,
    "offset": 0,
    "total": 1,
    "count": 1
  }
}
```

### GET /products/{id}
Detail view response schema. Returns all media URLs.
```json
{
  "id": "prod_1f5e82a3c9b7",
  "name": "Mechanical Keyboard",
  "sku": "KEY-MX-01",
  "image_urls": [
    "https://cdn.example.com/products/kbd-1.jpg",
    "https://cdn.example.com/products/kbd-2.jpg"
  ],
  "video_urls": [
    "https://cdn.example.com/products/kbd-video.mp4"
  ],
  "created_at": "2026-05-21T14:30:00Z"
}
```

---

## Validation & Limits

- **SKU Uniqueness**: Creating a product with an existing `sku` yields a `409 Conflict`.
- **Empty Fields**: `name` and `sku` are required and cannot be empty or contain only whitespace.
- **URL Schema**: Must start with `http://` or `https://`.
- **URL Length**: Maximum 2048 characters per URL.
- **Max URLs per Request**: Maximum 20 image URLs and 20 video URLs are allowed per request. Requests exceeding this limit return `400 Bad Request`.

---

## Production Limitations (Part 1 Rate Limiter)

1. **Single Instance State**: Because stats and logs are stored in-memory in maps, restarting the Go service completely resets all counters and histories.
2. **Distributed Deployments (Scaling Out)**: If you run multiple instances of this service behind a load balancer, requests for the same `user_id` will be routed to different instances. Each instance will only have a partial view of the user's request history, allowing the user to bypass the 5-requests-per-minute limit.
3. **Solution for Production**: Migrate the in-memory rate-limiter to **Redis** using a sliding window script (using sorted sets, `ZADD`, `ZREMRANGEBYSCORE`, and `ZCARD`) or token bucket. Since Redis is a central shared memory store, multiple API instances can query it concurrently and maintain accurate rate-limiting globally.

---

## How to Run the Server

### Prerequisites
- Go 1.22 or higher installed.

### Start the Server
Run the command below in the project directory. The server runs on port `8080` by default.

```bash
go run main.go
```

You can customize the listening port using the `-port` flag:
```bash
go run main.go -port 9090
```

### Run Unit & Integration Tests
We provide a comprehensive test suite covering validation, concurrency safety, and performance layout details:

```bash
go test -v ./...
```

---

## Example Curl Commands

### Part 1: Rate Limiter

#### 1. POST /request (Acceptable Request)
Submit a valid payload for a user.
```bash
curl -X POST http://localhost:8080/request \
  -H "Content-Type: application/json" \
  -d "{\"user_id\": \"user_alice\", \"payload\": {\"item\": \"coffee\", \"quantity\": 2}}"
```

#### 2. POST /request (Trigger 429 Rate Limit)
Run this command 6 times rapidly to trigger rate limiting for `user_alice`:
```bash
curl -X POST http://localhost:8080/request \
  -H "Content-Type: application/json" \
  -d "{\"user_id\": \"user_alice\", \"payload\": \"ping\"}"
```

#### 3. GET /stats
Check rate-limiting statistics.
```bash
curl http://localhost:8080/stats
```

---

### Part 2: Product Catalog

#### 1. POST /products (Create Product)
```bash
curl -X POST http://localhost:8080/products \
  -H "Content-Type: application/json" \
  -d "{\"name\": \"Wireless Mouse\", \"sku\": \"MS-WRLSS-01\", \"image_urls\": [\"https://cdn.example.com/products/ms-01/front.jpg\", \"https://cdn.example.com/products/ms-01/side.jpg\"], \"video_urls\": [\"https://cdn.example.com/products/ms-01/demo.mp4\"]}"
```

#### 2. GET /products (List Products with Pagination)
Default limit is 20, max limit is 100.
```bash
curl "http://localhost:8080/products?limit=5&offset=0"
```

#### 3. GET /products/{id} (Get Product Detail)
Retrieve the full product with all media URLs. Replace `{id}` with the product ID returned during creation (e.g. `prod_xxxx`).
```bash
curl http://localhost:8080/products/prod_xxxx
```

#### 4. POST /products/{id}/media (Append Media URLs)
Append new media to the product. Replace `{id}` with the product ID (e.g. `prod_xxxx`).
```bash
curl -X POST http://localhost:8080/products/prod_xxxx/media \
  -H "Content-Type: application/json" \
  -d "{\"image_urls\": [\"https://cdn.example.com/products/ms-01/packaging.jpg\"], \"video_urls\": []}"
```

---

## AI Tools Acknowledgment
This application was built in partnership with **Antigravity**, a Google DeepMind agentic AI coding assistant. Antigravity was used to:
1. Generate the initial boilerplate for Go modules and routing.
2. Structure the split in-memory datastore for optimized memory and serialization queries.
3. Design and implement the concurrent-safe rate limiting tests.
4. Document API schemas and curl test cases.
