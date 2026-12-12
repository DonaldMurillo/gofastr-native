import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.MessageDigest;
import java.security.PublicKey;
import java.security.Signature;
import java.util.*;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

class PlayBillingGuards {
    private static final String PRODUCT = "demo.unlock", SUB = "demo.monthly", OTHER = "demo.other", PACKAGE = "dev.test.billing";
    private static final String RECEIPT = "{\"productId\":\"demo.unlock\"}";
    private final String packageName = PACKAGE;
    private final PublicKey key;
    private final Set<String> nonConsumables = Set.of(PRODUCT);
    private final Set<String> subscriptionIDs = Set.of(SUB);
    private final Flow flow = new Flow();

    PlayBillingGuards(PublicKey key) { this.key = key; }

    // Adapter guards

    private static JSONObject wire(Object result) { throw new AssertionError("real checkout used in fixture"); }

    private void requests() {
        List<JSONObject> replies = new ArrayList<>();
        perform(JSON.object("operation", "products", "productIds", new JSONArray(OTHER)), replies::add);
        check(flow.calls == 0 && "completed".equals(replies.remove(0).optString("status")), "unlisted product lookup reached Play");
        perform(JSON.object("operation", "products", "productIds", new JSONArray(PRODUCT, SUB, OTHER)), replies::add);
        check(flow.calls == 1 && flow.ids.equals(List.of(PRODUCT, SUB)), "unlisted catalog ID reached Play");
        perform(JSON.object("operation", "purchase", "productId", OTHER), () -> true, replies::add);
        check(flow.calls == 1 && "unsupported".equals(replies.remove(0).optString("status")), "unlisted checkout reached Play");
        perform(JSON.object("operation", "subscriptionStatus", "productId", OTHER), replies::add);
        check(flow.calls == 1 && "completed".equals(replies.remove(0).optString("status")), "unlisted subscriptionStatus reached Play");
        perform(JSON.object("operation", "subscriptionStatus", "productId", SUB), replies::add);
        check(flow.calls == 2 && SUB.equals(flow.product) && replies.isEmpty(), "listed subscriptionStatus was refused");
        for (String id : List.of("123", "play_" + "a".repeat(63), "play_" + "z".repeat(64))) {
            perform(JSON.object("operation", "finish", "transactionId", id), replies::add);
            check(flow.calls == 2 && "unsupported".equals(replies.remove(0).optString("status")), "invalid acknowledgement reached Play");
        }
        perform(JSON.object("operation", "finish", "transactionId", "play_" + "a".repeat(64)), replies::add);
        check(flow.calls == 3 && replies.isEmpty(), "valid acknowledgement ID was refused");
    }

    private void records(String signature, String invalidSignature) {
        Purchase.Product item = new Purchase.Product(PRODUCT, 1, false);
        Purchase valid = new Purchase(PACKAGE, signature, item);
        check(purchases(Code.OK, List.of(valid), ProductType.NON_CONSUMABLE).get(0).state == State.PURCHASED, "valid signed purchase was refused");
        check(purchases(Code.OK, List.of(new Purchase(PACKAGE, signature, new Purchase.Product(OTHER, 1, false))), ProductType.NON_CONSUMABLE).isEmpty(),
            "unlisted purchase reached the result");
        check(purchases(Code.OK, List.of(valid), ProductType.AUTO_RENEWABLE).isEmpty(),
            "one-time catalog product was returned as a subscription");
        for (Purchase record : List.of(
                new Purchase(PACKAGE, "", item),
                new Purchase(PACKAGE, "bad signature", item),
                new Purchase(PACKAGE, invalidSignature, item),
                new Purchase("dev.test.other", signature, item),
                new Purchase(PACKAGE, signature, item, item),
                new Purchase(PACKAGE, signature, new Purchase.Product(PRODUCT, 2, false)),
                new Purchase(PACKAGE, signature, new Purchase.Product(PRODUCT, 1, true)))) {
            List<Owned> outcomes = purchases(Code.OK, List.of(record), ProductType.NON_CONSUMABLE);
            check(!outcomes.isEmpty() && outcomes.stream().allMatch(owned -> owned.state == State.INVALID),
                "invalid INAPP purchase was accepted");
        }

        Purchase.Product subRenew = new Purchase.Product(SUB, 1, true);
        Purchase.Product subNonRenew = new Purchase.Product(SUB, 1, false);
        Owned validSubRenew = purchases(Code.OK, List.of(new Purchase(PACKAGE, signature, subRenew)), ProductType.AUTO_RENEWABLE).get(0);
        check(validSubRenew.state == State.PURCHASED && validSubRenew.autoRenewing && validSubRenew.type == ProductType.AUTO_RENEWABLE,
            "valid renewing SUBS purchase was refused");
        Owned validSubNonRenew = purchases(Code.OK, List.of(new Purchase(PACKAGE, signature, subNonRenew)), ProductType.AUTO_RENEWABLE).get(0);
        check(validSubNonRenew.state == State.PURCHASED && !validSubNonRenew.autoRenewing && validSubNonRenew.type == ProductType.AUTO_RENEWABLE,
            "valid non-renewing SUBS purchase was refused");
        for (Purchase record : List.of(
                new Purchase(PACKAGE, "", subRenew),
                new Purchase(PACKAGE, "bad signature", subRenew),
                new Purchase(PACKAGE, invalidSignature, subRenew),
                new Purchase("dev.test.other", signature, subRenew),
                new Purchase(PACKAGE, signature, subRenew, subRenew),
                new Purchase(PACKAGE, signature, new Purchase.Product(SUB, 2, true)))) {
            List<Owned> outcomes = purchases(Code.OK, List.of(record), ProductType.AUTO_RENEWABLE);
            check(!outcomes.isEmpty() && outcomes.stream().allMatch(owned -> owned.state == State.INVALID),
                "invalid SUBS purchase was accepted");
        }
    }

    public static void main(String[] args) throws Exception {
        KeyPairGenerator generator = KeyPairGenerator.getInstance("RSA");
        generator.initialize(2048);
        KeyPair keys = generator.generateKeyPair();
        Signature signer = Signature.getInstance("SHA1withRSA");
        signer.initSign(keys.getPrivate());
        signer.update(RECEIPT.getBytes(StandardCharsets.UTF_8));
        byte[] signed = signer.sign();
        var encoder = java.util.Base64.getEncoder();
        String signature = encoder.encodeToString(signed);
        signed[0] ^= 1;
        PlayBillingGuards fixture = new PlayBillingGuards(keys.getPublic());
        fixture.requests();
        fixture.records(signature, encoder.encodeToString(signed));
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    enum Code { OK }
    enum State { PENDING, PURCHASED, INVALID }
    enum ProductType { NON_CONSUMABLE, AUTO_RENEWABLE }

    static class Owned {
        final State state;
        final ProductType type;
        final boolean autoRenewing;
        Owned(String product, ProductType type, State state, String id, String token, long time, boolean acknowledged, boolean autoRenewing) {
            this.type = type; this.state = state; this.autoRenewing = autoRenewing;
        }
    }

    static class Purchase {
        static class PurchaseState { static final int PENDING = 2, PURCHASED = 1; }
        static class Product {
            final String id;
            final int quantity;
            final boolean recurring;
            Product(String id, int quantity, boolean recurring) { this.id = id; this.quantity = quantity; this.recurring = recurring; }
            String getProductId() { return id; }
            int getQuantity() { return quantity; }
            Boolean isAutoRenewing() { return recurring; }
        }
        final String namespace, signature;
        final List<Product> products;
        Purchase(String namespace, String signature, Product... products) {
            this.namespace = namespace; this.signature = signature; this.products = List.of(products);
        }
        List<Product> getProductsList() { return products; }
        String getPackageName() { return namespace; }
        String getPurchaseToken() { return "test-token"; }
        int getPurchaseState() { return PurchaseState.PURCHASED; }
        long getPurchaseTime() { return 1; }
        boolean isAcknowledged() { return false; }
        String getOriginalJson() { return RECEIPT; }
        String getSignature() { return signature; }
    }

    static class Flow {
        int calls;
        List<String> ids;
        String product;
        void run(String op, List<String> ids, String product, String transaction, BooleanSupplier ownsAction, Consumer<Object> reply) {
            calls++;
            this.ids = ids;
            this.product = product;
        }
    }

    static class JSONObject {
        final Map<String,Object> values = new HashMap<>();
        String optString(String key) { return (String) values.getOrDefault(key, ""); }
    }
    static class JSONArray {
        final List<String> values;
        JSONArray(String... items) { values = List.of(items); }
        int length() { return values.size(); }
        String optString(int index) { return values.get(index); }
    }
    static class JSON {
        static JSONObject object(Object... values) {
            JSONObject json = new JSONObject();
            for (int i = 0; i < values.length; i += 2) json.values.put((String) values[i], values[i+1]);
            return json;
        }
        static JSONArray array(JSONObject value, String name) {
            return (JSONArray) value.values.getOrDefault(name, new JSONArray());
        }
    }
    static class Services {
        static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
    }
    static class Base64 {
        static final int NO_WRAP = 2;
        static byte[] decode(String value, int flags) { return java.util.Base64.getDecoder().decode(value); }
    }
}
