package previewhost

// previewBridgePath is where the preview server relays the page's bridge
// messages. The server never proxies a /__gofastr/ path to the app.
const PreviewBridgePath = "/__gofastr/bridge"

// previewTokenHeader authenticates every request from the preview server
// to the child app process. Direct requests to the child's port without
// this per-process secret are refused.
const PreviewTokenHeader = "X-Gofastr-Preview-Token"
