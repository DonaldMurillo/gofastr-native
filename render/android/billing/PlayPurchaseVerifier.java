package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.security.PublicKey;
import java.security.Signature;

final class PlayPurchaseVerifier {
    private PlayPurchaseVerifier() {}

    // This is the signature format of Play's signed purchase JSON.
    static boolean verifies(PublicKey key, String receipt, byte[] signature) {
        try {
            Signature verifier = Signature.getInstance("SHA1withRSA");
            verifier.initVerify(key);
            verifier.update(receipt.getBytes(StandardCharsets.UTF_8));
            return verifier.verify(signature);
        } catch (GeneralSecurityException e) {
            return false;
        }
    }

    static String id(String packageName, String token) {
        try {
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            digest.update(packageName.getBytes(StandardCharsets.UTF_8));
            digest.update((byte) 0);
            StringBuilder id = new StringBuilder("play_");
            for (byte b : digest.digest(token.getBytes(StandardCharsets.UTF_8))) {
                id.append(Character.forDigit((b & 0xff) >>> 4, 16));
                id.append(Character.forDigit(b & 15, 16));
            }
            return id.toString();
        } catch (GeneralSecurityException e) {
            throw new IllegalStateException(e);
        }
    }
}
