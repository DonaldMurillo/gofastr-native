package dev.gofastr.nativeui;

import android.content.Intent;
import android.util.Base64;
import com.android.billingclient.api.*;
import org.json.JSONArray;
import org.json.JSONObject;
import java.security.KeyFactory;
import java.security.PublicKey;
import java.security.spec.X509EncodedKeySpec;
import java.util.*;
import java.util.function.BiConsumer;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

import static dev.gofastr.nativeui.PlayPurchaseFlow.*;

/** Adapts Play's one-time product API. Receipts and tokens stay in this provider. */
public final class PlayBilling implements IAP {
    private static final String INAPP = BillingClient.ProductType.INAPP;
    private static final List<String> OPERATIONS = Collections.unmodifiableList(
            Arrays.asList("products", "purchase", "entitlements", "finish"));
    private final GofastrActivity host;
    private final String packageName;
    private final PublicKey key;
    private final Set<String> allowed;
    private final PlayPurchaseFlow flow;

    public static IAP create(GofastrActivity host, BooleanSupplier foreground, String licenseKey, List<String> ids) {
        Intent lookup = new Intent("com.android.vending.billing.InAppBillingService.BIND").setPackage("com.android.vending");
        if (host.getPackageManager().resolveService(lookup, 0) == null) return null;
        try {
            PublicKey key = KeyFactory.getInstance("RSA").generatePublic(
                    new X509EncodedKeySpec(Base64.decode(licenseKey, Base64.NO_WRAP)));
            return new PlayBilling(host, foreground, key, ids);
        } catch (java.security.GeneralSecurityException | IllegalArgumentException invalidKey) {
            return null;
        }
    }

    private PlayBilling(GofastrActivity host, BooleanSupplier foreground, PublicKey key, List<String> ids) {
        this.host=host; this.packageName=host.getPackageName(); this.key=key;
        this.allowed=new HashSet<>(ids);
        this.flow=new PlayPurchaseFlow(ClientAdapter::new, (millis, action) -> {
            host.main.postDelayed(action, millis);
            return () -> host.main.removeCallbacks(action);
        }, foreground);
    }

    @Override public List<String> operations() { return OPERATIONS; }

    @Override public void perform(JSONObject operation, Consumer<JSONObject> reply) {
        String op = operation.optString("operation");
        String product = operation.optString("productId");
        String transaction = operation.optString("transactionId");
        List<String> ids = new ArrayList<>();
        JSONArray requested = JSON.array(operation, "productIds");
        for (int i=0; i<requested.length(); i++) {
            String id = requested.optString(i);
            if (allowed.contains(id)) ids.add(id);
        }
        if ("products".equals(op) && ids.isEmpty()) {
            reply.accept(JSON.object("status", "completed", "iap", JSON.object()));
            return;
        }
        if (("purchase".equals(op) && !allowed.contains(product))
                || ("finish".equals(op) && !transaction.matches("play_[0-9a-f]{64}"))) {
            reply.accept(Services.outcome("unsupported", "This purchase is outside the Google Play catalog."));
            return;
        }
        flow.run(op, ids, product, transaction, result -> reply.accept(wire(result)));
    }

    @Override public void close() { flow.close(); }

    private static JSONObject wire(Result result) {
        if (!"completed".equals(result.status)) return Services.outcome(result.status, result.message);
        JSONObject payload = JSON.object();
        if (result.products != null) {
            JSONArray products = new JSONArray();
            for (Product item : result.products) {
                products.put(JSON.object("id", item.id, "type", "nonConsumable",
                        "displayName", item.name, "description", item.description, "displayPrice", item.price));
            }
            payload = JSON.object("products", products);
        } else if (result.owned != null) {
            JSONArray owned = new JSONArray();
            for (Owned item : result.owned) owned.put(transaction(item));
            payload = JSON.object("transactions", owned);
        } else if (result.pending) {
            payload = JSON.object("purchaseState", "pending");
        } else if (result.purchase != null) {
            payload = JSON.object("purchaseState", "purchased", "transaction", transaction(result.purchase));
        }
        return JSON.object("status", "completed", "iap", payload);
    }

    private static JSONObject transaction(Owned item) {
        return JSON.object("id", item.id, "originalId", item.id, "productId", item.product,
                "type", "nonConsumable", "purchasedAt", item.time);
    }

    private List<Owned> purchases(Code code, List<Purchase> purchases) {
        if (code != Code.OK) return Collections.emptyList();
        if (purchases == null || purchases.size() > 1_000) throw new IllegalArgumentException("Unexpected Play response");
        List<Owned> records = new ArrayList<>();
        for (Purchase purchase : purchases) {
            List<Purchase.Product> products = purchase.getProductsList();
            for (Purchase.Product product : products) {
                if (!allowed.contains(product.getProductId())) continue;
                records.add(owned(purchase, product, products.size() == 1));
            }
        }
        return records;
    }

    private Owned owned(Purchase purchase, Purchase.Product line, boolean singleProduct) {
        String product = line.getProductId();
        String token = purchase.getPurchaseToken();
        boolean matches = singleProduct && packageName.equals(purchase.getPackageName())
                && line.getQuantity() == 1 && !Boolean.TRUE.equals(line.isAutoRenewing())
                && !token.isEmpty() && token.length() <= 4096;
        if (matches && purchase.getPurchaseState() == Purchase.PurchaseState.PENDING) {
            return new Owned(product, State.PENDING, PlayPurchaseVerifier.id(packageName, token), "", 0, false);
        }
        if (matches && purchase.getPurchaseState() == Purchase.PurchaseState.PURCHASED
                && purchase.getPurchaseTime() > 0 && verified(purchase)) {
            return new Owned(product, State.PURCHASED, PlayPurchaseVerifier.id(packageName, token),
                    token, purchase.getPurchaseTime(), purchase.isAcknowledged());
        }
        return new Owned(product, State.INVALID, "", "", 0, false);
    }

    private boolean verified(Purchase purchase) {
        String receipt = purchase.getOriginalJson();
        String signature = purchase.getSignature();
        if (receipt.isEmpty() || receipt.length() > 32_768 || signature.isEmpty() || signature.length() > 4096) return false;
        try { return PlayPurchaseVerifier.verifies(key, receipt, Base64.decode(signature, Base64.NO_WRAP)); }
        catch (IllegalArgumentException invalidSignature) { return false; }
    }

    private static Code response(BillingResult result) {
        switch (result.getResponseCode()) {
            case BillingClient.BillingResponseCode.OK: return Code.OK;
            case BillingClient.BillingResponseCode.USER_CANCELED: return Code.CANCELLED;
            case BillingClient.BillingResponseCode.BILLING_UNAVAILABLE:
            case BillingClient.BillingResponseCode.FEATURE_NOT_SUPPORTED: return Code.UNAVAILABLE;
            case BillingClient.BillingResponseCode.ITEM_ALREADY_OWNED: return Code.ALREADY_OWNED;
            default: return Code.FAILED;
        }
    }

    private final class ClientAdapter implements Client {
        private final BillingClient client;
        private boolean closed;

        ClientAdapter(BiConsumer<Code,List<Owned>> updates) {
            client = BillingClient.newBuilder(host)
                    .setListener((result, purchases) -> receivePurchases(result, purchases, updates))
                    .enablePendingPurchases(PendingPurchasesParams.newBuilder().enableOneTimeProducts().build())
                    .build();
        }

        private void post(Runnable callback) {
            host.main.post(() -> { if (!closed) callback.run(); });
        }

        private void receivePurchases(BillingResult result, List<Purchase> purchases, BiConsumer<Code,List<Owned>> reply) {
            post(() -> {
                Code code = response(result);
                List<Owned> records;
                try { records = purchases(code, purchases); }
                catch (RuntimeException invalid) { reply.accept(Code.FAILED, Collections.emptyList()); return; }
                reply.accept(code, records);
            });
        }

        @Override public void connect(Consumer<Code> reply) {
            client.startConnection(new BillingClientStateListener() {
                public void onBillingSetupFinished(BillingResult result) { post(() -> reply.accept(response(result))); }
                public void onBillingServiceDisconnected() { post(() -> reply.accept(Code.FAILED)); }
            });
        }

        @Override public void products(List<String> ids, BiConsumer<Code,List<Product>> reply) {
            List<QueryProductDetailsParams.Product> query = new ArrayList<>();
            for (String id : ids) query.add(QueryProductDetailsParams.Product.newBuilder().setProductId(id).setProductType(INAPP).build());
            client.queryProductDetailsAsync(QueryProductDetailsParams.newBuilder().setProductList(query).build(), (result, details) ->
                    post(() -> {
                        Code code = response(result);
                        List<Product> products = new ArrayList<>();
                        try {
                            if (code == Code.OK) {
                                for (ProductDetails detail : details.getProductDetailsList()) {
                                    Product item = product(detail);
                                    if (item != null) products.add(item);
                                }
                            }
                        } catch (RuntimeException invalid) {
                            reply.accept(Code.FAILED, Collections.emptyList());
                            return;
                        }
                        reply.accept(code, products);
                    }));
        }

        private Product product(ProductDetails details) {
            String owner = details.getPackageName();
            if (!INAPP.equals(details.getProductType()) || !allowed.contains(details.getProductId())
                    || (owner != null && !owner.isEmpty() && !packageName.equals(owner))) return null;
            List<ProductDetails.OneTimePurchaseOfferDetails> options = details.getOneTimePurchaseOfferDetailsList();
            if (options == null || options.isEmpty()) {
                ProductDetails.OneTimePurchaseOfferDetails legacy = details.getOneTimePurchaseOfferDetails();
                if (legacy == null) return null;
                options = Collections.singletonList(legacy);
            }
            if (options.size() != 1) return null;
            ProductDetails.OneTimePurchaseOfferDetails offer = options.get(0);
            if (offer.getRentalDetails() != null || offer.getPreorderDetails() != null
                    || (offer.getOfferId() != null && !offer.getOfferId().isEmpty())
                    || offer.getFormattedPrice().trim().isEmpty() || details.getName().trim().isEmpty()) return null;
            return new Product(details.getProductId(), details.getName(), details.getDescription(),
                    offer.getFormattedPrice(), () -> launch(details, offer));
        }

        private Code launch(ProductDetails details, ProductDetails.OneTimePurchaseOfferDetails offer) {
            BillingFlowParams.ProductDetailsParams.Builder product = BillingFlowParams.ProductDetailsParams.newBuilder()
                    .setProductDetails(details);
            String offerToken = offer.getOfferToken();
            if (offerToken != null && !offerToken.isEmpty()) product.setOfferToken(offerToken);
            BillingFlowParams params = BillingFlowParams.newBuilder()
                    .setProductDetailsParamsList(Collections.singletonList(product.build())).build();
            return response(client.launchBillingFlow(host, params));
        }

        @Override public void owned(BiConsumer<Code,List<Owned>> reply) {
            client.queryPurchasesAsync(QueryPurchasesParams.newBuilder().setProductType(INAPP).build(),
                    (result, purchases) -> receivePurchases(result, purchases, reply));
        }

        @Override public void acknowledge(String token, Consumer<Code> reply) {
            client.acknowledgePurchase(AcknowledgePurchaseParams.newBuilder().setPurchaseToken(token).build(),
                    result -> post(() -> reply.accept(response(result))));
        }

        @Override public void close() { closed = true; client.endConnection(); }
    }
}
