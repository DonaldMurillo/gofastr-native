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

/** Adapts Play's one-time product (non-consumable and consumable) and auto-renewable subscription APIs. Receipts and tokens stay in this provider. */
public final class PlayBilling implements IAP {
    private static final String INAPP = BillingClient.ProductType.INAPP;
    private static final String SUBS = BillingClient.ProductType.SUBS;
    private static final List<String> OPERATIONS = Collections.unmodifiableList(
            Arrays.asList("products", "purchase", "entitlements", "updates", "subscriptionStatus", "finish"));
    private final GofastrActivity host;
    private final String packageName;
    private final PublicKey key;
    private final Set<String> nonConsumables;
    private final Set<String> consumables;
    private final Set<String> subscriptionIDs;
    private final PlayPurchaseFlow flow;

    public static IAP create(GofastrActivity host, String licenseKey, List<String> nonConsumables, List<String> subscriptions) {
        return create(host, licenseKey, nonConsumables, subscriptions, Collections.emptyList());
    }

    public static IAP create(GofastrActivity host, String licenseKey, List<String> nonConsumables, List<String> subscriptions, List<String> consumables) {
        Intent lookup = new Intent("com.android.vending.billing.InAppBillingService.BIND").setPackage("com.android.vending");
        if (host.getPackageManager().resolveService(lookup, 0) == null) return null;
        Set<String> nonConsumableSet = nonConsumables == null ? Collections.emptySet() : new HashSet<>(nonConsumables);
        Set<String> subscriptionSet = subscriptions == null ? Collections.emptySet() : new HashSet<>(subscriptions);
        Set<String> consumableSet = consumables == null ? Collections.emptySet() : new HashSet<>(consumables);
        int total = nonConsumableSet.size() + subscriptionSet.size() + consumableSet.size();
        if (total == 0) return null;
        Set<String> combined = new HashSet<>(total);
        combined.addAll(nonConsumableSet);
        combined.addAll(subscriptionSet);
        combined.addAll(consumableSet);
        if (combined.size() != total) return null;
        try {
            PublicKey key = KeyFactory.getInstance("RSA").generatePublic(
                    new X509EncodedKeySpec(Base64.decode(licenseKey, Base64.NO_WRAP)));
            return new PlayBilling(host, key, nonConsumableSet, subscriptionSet, consumableSet);
        } catch (java.security.GeneralSecurityException | IllegalArgumentException invalidKey) {
            return null;
        }
    }

    private PlayBilling(GofastrActivity host, PublicKey key, Set<String> nonConsumables, Set<String> subscriptions, Set<String> consumables) {
        this.host=host; this.packageName=host.getPackageName(); this.key=key;
        this.nonConsumables=nonConsumables;
        this.subscriptionIDs=subscriptions;
        this.consumables=consumables;
        this.flow=new PlayPurchaseFlow(ClientAdapter::new, (millis, action) -> {
            host.main.postDelayed(action, millis);
            return () -> host.main.removeCallbacks(action);
        });
    }

    @Override public List<String> operations() { return OPERATIONS; }

    @Override public void perform(JSONObject operation, Consumer<JSONObject> reply) {
        perform(operation, () -> false, reply);
    }

    @Override public void perform(JSONObject operation, BooleanSupplier ownsAction, Consumer<JSONObject> reply) {
        String op = operation.optString("operation");
        if ("purchase".equals(op) && !ownsAction.getAsBoolean()) {
            reply.accept(Services.outcome("cancelled", "Choose a purchase action while the app is open."));
            return;
        }
        String product = operation.optString("productId");
        String transaction = operation.optString("transactionId");
        List<String> ids = new ArrayList<>();
        JSONArray requested = JSON.array(operation, "productIds");
        for (int i=0; i<requested.length(); i++) {
            String id = requested.optString(i);
            if (configured(id)) ids.add(id);
        }
        if ("products".equals(op) && ids.isEmpty()) {
            reply.accept(JSON.object("status", "completed", "iap", JSON.object()));
            return;
        }
        if ("entitlements".equals(op) && nonConsumables.isEmpty() && subscriptionIDs.isEmpty()) {
            reply.accept(JSON.object("status", "completed", "iap", JSON.object("transactions", new JSONArray())));
            return;
        }
        if ("subscriptionStatus".equals(op) && !subscriptionIDs.contains(product)) {
            reply.accept(JSON.object("status", "completed", "iap", JSON.object("subscriptions", new JSONArray())));
            return;
        }
        if (("purchase".equals(op) && !configured(product))
                || ("finish".equals(op) && !transaction.matches("play_[0-9a-f]{64}"))) {
            reply.accept(Services.outcome("unsupported", "This purchase is outside the Google Play catalog."));
            return;
        }
        flow.run(op, ids, product, transaction, ownsAction, result -> reply.accept(wire(result)));
    }

    @Override public void close() { flow.close(); }

    @Override public void hostStopped() { flow.hostStopped(); }

    private boolean configured(String id) {
        return nonConsumables.contains(id) || consumables.contains(id) || subscriptionIDs.contains(id);
    }

    private ProductType inappType(String id) {
        if (consumables.contains(id)) return ProductType.CONSUMABLE;
        if (nonConsumables.contains(id)) return ProductType.NON_CONSUMABLE;
        return null;
    }

    private boolean hasInApp() {
        return !nonConsumables.isEmpty() || !consumables.isEmpty();
    }

    private static JSONObject wire(Result result) {
        if (!"completed".equals(result.status)) return Services.outcome(result.status, result.message);
        JSONObject payload = JSON.object();
        if (result.products != null) {
            JSONArray products = new JSONArray();
            for (Product item : result.products) {
                products.put(JSON.object("id", item.id, "type", item.type.wire,
                        "displayName", item.name, "description", item.description, "displayPrice", item.price));
            }
            payload = JSON.object("products", products);
        } else if (result.owned != null) {
            JSONArray owned = new JSONArray();
            for (Owned item : result.owned) owned.put(transaction(item));
            payload = JSON.object("transactions", owned);
        } else if (result.subscriptions != null) {
            JSONArray subscriptions = new JSONArray();
            for (Owned item : result.subscriptions) {
                subscriptions.put(JSON.object("state", "subscribed",
                        "autoRenews", item.autoRenewing, "transaction", transaction(item)));
            }
            payload = JSON.object("subscriptions", subscriptions);
        } else if (result.pending) {
            payload = JSON.object("purchaseState", "pending");
        } else if (result.purchase != null) {
            payload = JSON.object("purchaseState", "purchased", "transaction", transaction(result.purchase));
        }
        return JSON.object("status", "completed", "iap", payload);
    }

    private static JSONObject transaction(Owned item) {
        return JSON.object("id", item.id, "originalId", item.id, "productId", item.product,
                "type", item.type.wire, "purchasedAt", item.time);
    }

    private List<Owned> purchases(Code code, List<Purchase> purchases, String storeType) {
        if (code != Code.OK) return Collections.emptyList();
        if (purchases == null || purchases.size() > 1_000) throw new IllegalArgumentException("Unexpected Play response");
        List<Owned> records = new ArrayList<>();
        for (Purchase purchase : purchases) {
            if (purchase == null) continue;
            List<Purchase.Product> products = purchase.getProductsList();
            if (products == null) continue;
            for (Purchase.Product product : products) {
                if (product == null) continue;
                String id = product.getProductId();
                ProductType recordType;
                if (storeType == null) {
                    if (!configured(id)) continue;
                    recordType = null;
                } else if (INAPP.equals(storeType)) {
                    recordType = inappType(id);
                    if (recordType == null) continue;
                } else if (SUBS.equals(storeType)) {
                    if (!subscriptionIDs.contains(id)) continue;
                    recordType = ProductType.AUTO_RENEWABLE;
                } else {
                    continue;
                }
                records.add(owned(purchase, product, products.size() == 1, recordType));
            }
        }
        return records;
    }

    private Owned owned(Purchase purchase, Purchase.Product line, boolean singleProduct, ProductType type) {
        String product = line.getProductId();
        String token = purchase.getPurchaseToken();
        boolean autoRenewing = Boolean.TRUE.equals(line.isAutoRenewing());
        boolean oneTime = type == ProductType.NON_CONSUMABLE || type == ProductType.CONSUMABLE || inappType(product) != null;
        boolean matches = singleProduct && packageName.equals(purchase.getPackageName())
                && line.getQuantity() == 1
                && (!oneTime || !autoRenewing)
                && token != null && !token.isEmpty() && token.length() <= 4096;
        if (matches && purchase.getPurchaseState() == Purchase.PurchaseState.PENDING) {
            return new Owned(product, type, State.PENDING, PlayPurchaseVerifier.id(packageName, token), "", 0, false, autoRenewing);
        }
        if (matches && purchase.getPurchaseState() == Purchase.PurchaseState.PURCHASED
                && purchase.getPurchaseTime() > 0 && verified(purchase)) {
            return new Owned(product, type, State.PURCHASED, PlayPurchaseVerifier.id(packageName, token),
                    token, purchase.getPurchaseTime(), purchase.isAcknowledged(), autoRenewing);
        }
        return new Owned(product, type, State.INVALID, "", "", 0, false, false);
    }

    private boolean verified(Purchase purchase) {
        String receipt = purchase.getOriginalJson();
        String signature = purchase.getSignature();
        if (receipt == null || receipt.isEmpty() || receipt.length() > 32_768
                || signature == null || signature.isEmpty() || signature.length() > 4096) return false;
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
            case BillingClient.BillingResponseCode.ITEM_NOT_OWNED: return Code.NOT_OWNED;
            case BillingClient.BillingResponseCode.SERVICE_DISCONNECTED: return Code.DISCONNECTED;
            default: return Code.FAILED;
        }
    }

    private final class ClientAdapter implements Client {
        private final BillingClient client;
        private boolean closed;

        ClientAdapter(BiConsumer<Code,List<Owned>> updates) {
            client = BillingClient.newBuilder(host)
                    .setListener((result, purchases) -> receivePurchases(result, purchases, null, updates))
                    .enablePendingPurchases(PendingPurchasesParams.newBuilder().enableOneTimeProducts().build())
                    .enableAutoServiceReconnection()
                    .build();
        }

        private void post(Runnable callback) {
            host.main.post(() -> { if (!closed) callback.run(); });
        }

        private void receivePurchases(BillingResult result, List<Purchase> purchases, String storeType, BiConsumer<Code,List<Owned>> reply) {
            post(() -> {
                Code code = response(result);
                List<Owned> records;
                try { records = purchases(code, purchases, storeType); }
                catch (RuntimeException invalid) { reply.accept(Code.FAILED, Collections.emptyList()); return; }
                reply.accept(code, records);
            });
        }

        @Override public void connect(Consumer<Code> reply) {
            client.startConnection(new BillingClientStateListener() {
                public void onBillingSetupFinished(BillingResult result) { post(() -> reply.accept(response(result))); }
                public void onBillingServiceDisconnected() { post(() -> reply.accept(Code.DISCONNECTED)); }
            });
        }

        @Override public void products(List<String> ids, BiConsumer<Code,List<Product>> reply) {
            List<String> inappIDs = new ArrayList<>();
            List<String> subsIDs = new ArrayList<>();
            for (String id : ids) {
                if (inappType(id) != null) inappIDs.add(id);
                if (subscriptionIDs.contains(id)) subsIDs.add(id);
            }
            if (inappIDs.isEmpty()) { queryProducts(subsIDs, SUBS, reply); return; }
            if (subsIDs.isEmpty()) { queryProducts(inappIDs, INAPP, reply); return; }
            queryProducts(inappIDs, INAPP, (inappCode, inappProducts) -> {
                if (inappCode != Code.OK) {
                    reply.accept(inappCode, Collections.emptyList());
                    return;
                }
                queryProducts(subsIDs, SUBS, (subsCode, subsProducts) -> {
                    if (subsCode != Code.OK) {
                        reply.accept(subsCode, Collections.emptyList());
                        return;
                    }
                    List<Product> combined = new ArrayList<>(inappProducts.size() + subsProducts.size());
                    combined.addAll(inappProducts);
                    combined.addAll(subsProducts);
                    reply.accept(Code.OK, combined);
                });
            });
        }

        private void queryProducts(List<String> ids, String type, BiConsumer<Code,List<Product>> reply) {
            if (ids.isEmpty()) { reply.accept(Code.OK, Collections.emptyList()); return; }
            List<QueryProductDetailsParams.Product> query = new ArrayList<>();
            for (String id : ids) query.add(QueryProductDetailsParams.Product.newBuilder().setProductId(id).setProductType(type).build());
            boolean[] done = {false};
            client.queryProductDetailsAsync(QueryProductDetailsParams.newBuilder().setProductList(query).build(), (result, details) ->
                    post(() -> {
                        if (done[0]) return;
                        done[0] = true;
                        Code code = response(result);
                        List<Product> products = new ArrayList<>();
                        try {
                            if (code == Code.OK) {
                                List<ProductDetails> list = details == null ? null : details.getProductDetailsList();
                                if (list != null) {
                                    for (ProductDetails detail : list) {
                                        Product item = product(detail, type);
                                        if (item != null) products.add(item);
                                    }
                                }
                            }
                        } catch (RuntimeException invalid) {
                            reply.accept(Code.FAILED, Collections.emptyList());
                            return;
                        }
                        reply.accept(code, products);
                    }));
        }

        private Product product(ProductDetails details, String expectedType) {
            if (details == null) return null;
            String owner = details.getPackageName();
            String type = details.getProductType();
            String name = details.getName();
            if (!expectedType.equals(type)
                    || (owner != null && !owner.isEmpty() && !packageName.equals(owner))
                    || name == null || name.trim().isEmpty()) return null;
            String description = details.getDescription() == null ? "" : details.getDescription();
            if (INAPP.equals(type)) {
                ProductType kind = inappType(details.getProductId());
                if (kind == null) return null;
                return oneTimeProduct(details, kind, name, description);
            }
            if (SUBS.equals(type)) {
                if (!subscriptionIDs.contains(details.getProductId())) return null;
                return subscriptionProduct(details, name, description);
            }
            return null;
        }

        private Product oneTimeProduct(ProductDetails details, ProductType kind, String name, String description) {
            List<ProductDetails.OneTimePurchaseOfferDetails> options = details.getOneTimePurchaseOfferDetailsList();
            if (options == null || options.isEmpty()) {
                ProductDetails.OneTimePurchaseOfferDetails legacy = details.getOneTimePurchaseOfferDetails();
                if (legacy == null) return null;
                options = Collections.singletonList(legacy);
            }
            if (options.size() != 1) return null;
            ProductDetails.OneTimePurchaseOfferDetails offer = options.get(0);
            String price = offer == null ? null : offer.getFormattedPrice();
            if (offer == null || offer.getRentalDetails() != null || offer.getPreorderDetails() != null
                    || (offer.getOfferId() != null && !offer.getOfferId().isEmpty())
                    || price == null || price.trim().isEmpty()) return null;
            return new Product(details.getProductId(), kind, name, description,
                    price, () -> launchOneTime(details, offer));
        }

        private Product subscriptionProduct(ProductDetails details, String name, String description) {
            List<ProductDetails.SubscriptionOfferDetails> offers = details.getSubscriptionOfferDetails();
            if (offers == null || offers.isEmpty()) return null;
            ProductDetails.SubscriptionOfferDetails selected = null;
            String selectedPrice = null;
            String selectedBasePlan = null;
            for (ProductDetails.SubscriptionOfferDetails offer : offers) {
                if (!isEligibleBasePlan(offer)) continue;
                String price = recurringPrice(offer);
                if (price == null) continue;
                String basePlan = offer.getBasePlanId() == null ? "" : offer.getBasePlanId();
                if (selected == null || compareBasePlans(basePlan, offer.getOfferToken(), selectedBasePlan, selected.getOfferToken()) < 0) {
                    selected = offer;
                    selectedPrice = price;
                    selectedBasePlan = basePlan;
                }
            }
            if (selected == null) return null;
            String offerToken = selected.getOfferToken();
            return new Product(details.getProductId(), ProductType.AUTO_RENEWABLE, name, description,
                    selectedPrice, () -> launchSubscription(details, offerToken));
        }

        private boolean isEligibleBasePlan(ProductDetails.SubscriptionOfferDetails offer) {
            if (offer == null || offer.getInstallmentPlanDetails() != null) return false;
            String offerId = offer.getOfferId();
            if (offerId != null && !offerId.isEmpty()) return false;
            String token = offer.getOfferToken();
            return token != null && !token.trim().isEmpty() && token.length() <= 4096;
        }

        private String recurringPrice(ProductDetails.SubscriptionOfferDetails offer) {
            ProductDetails.PricingPhases container = offer.getPricingPhases();
            List<ProductDetails.PricingPhase> phases = container == null ? null : container.getPricingPhaseList();
            if (phases == null || phases.isEmpty()) return null;
            String recurring = null;
            for (ProductDetails.PricingPhase phase : phases) {
                if (phase == null) continue;
                if (phase.getRecurrenceMode() == ProductDetails.RecurrenceMode.INFINITE_RECURRING) {
                    String formatted = phase.getFormattedPrice();
                    if (formatted != null && !formatted.trim().isEmpty()) recurring = formatted;
                }
            }
            return recurring;
        }

        private int compareBasePlans(String baseA, String tokenA, String baseB, String tokenB) {
            int cmp = baseA.compareTo(baseB);
            return cmp != 0 ? cmp : tokenA.compareTo(tokenB);
        }

        private Code launchOneTime(ProductDetails details, ProductDetails.OneTimePurchaseOfferDetails offer) {
            BillingFlowParams.ProductDetailsParams.Builder product = BillingFlowParams.ProductDetailsParams.newBuilder()
                    .setProductDetails(details);
            String offerToken = offer.getOfferToken();
            if (offerToken != null && !offerToken.isEmpty()) product.setOfferToken(offerToken);
            BillingFlowParams params = BillingFlowParams.newBuilder()
                    .setProductDetailsParamsList(Collections.singletonList(product.build())).build();
            return response(client.launchBillingFlow(host, params));
        }

        private Code launchSubscription(ProductDetails details, String offerToken) {
            if (offerToken == null || offerToken.trim().isEmpty()) return Code.FAILED;
            BillingFlowParams.ProductDetailsParams product = BillingFlowParams.ProductDetailsParams.newBuilder()
                    .setProductDetails(details)
                    .setOfferToken(offerToken)
                    .build();
            BillingFlowParams params = BillingFlowParams.newBuilder()
                    .setProductDetailsParamsList(Collections.singletonList(product)).build();
            return response(client.launchBillingFlow(host, params));
        }

        @Override public void owned(String product, BiConsumer<Code,List<Owned>> reply) {
            // Checkout knows the product. Recovery, updates and finish must search all configured types.
            if (!hasInApp() || subscriptionIDs.contains(product)) { subscriptions(reply); return; }
            if (subscriptionIDs.isEmpty() || inappType(product) != null) {
                queryOwned(INAPP, reply);
                return;
            }
            queryOwned(INAPP, (inappCode, inappRecords) -> {
                if (inappCode != Code.OK) {
                    reply.accept(inappCode, Collections.emptyList());
                    return;
                }
                subscriptions((subsCode, subsRecords) -> {
                    if (subsCode != Code.OK) {
                        reply.accept(subsCode, Collections.emptyList());
                        return;
                    }
                    List<Owned> combined = new ArrayList<>(inappRecords.size() + subsRecords.size());
                    combined.addAll(inappRecords);
                    combined.addAll(subsRecords);
                    reply.accept(Code.OK, combined);
                });
            });
        }

        @Override public void subscriptions(BiConsumer<Code,List<Owned>> reply) {
            queryOwned(SUBS, reply);
        }

        private void queryOwned(String productType, BiConsumer<Code,List<Owned>> reply) {
            boolean[] done = {false};
            client.queryPurchasesAsync(QueryPurchasesParams.newBuilder().setProductType(productType).build(),
                    (result, purchases) -> receivePurchases(result, purchases, productType, (code, records) -> {
                        if (done[0]) return;
                        done[0] = true;
                        reply.accept(code, records);
                    }));
        }

        @Override public void acknowledge(String token, Consumer<Code> reply) {
            client.acknowledgePurchase(AcknowledgePurchaseParams.newBuilder().setPurchaseToken(token).build(),
                    result -> post(() -> reply.accept(response(result))));
        }

        @Override public void consume(String token, Consumer<Code> reply) {
            client.consumeAsync(ConsumeParams.newBuilder().setPurchaseToken(token).build(),
                    (result, outToken) -> post(() -> reply.accept(response(result))));
        }

        @Override public void close() { closed = true; client.endConnection(); }
    }
}
