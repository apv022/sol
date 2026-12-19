package app.sol;

public class NoticePolicyTest {
    public static void main(String[] args) {
        String signer = new String(new char[64]).replace((char) 0, 'a');
        if (NoticePolicy.allowed(false, false, 0, 10) || NoticePolicy.allowed(true, true, 11, 10)
                || !NoticePolicy.allowed(true, false, 11, 10)
                || !NoticePolicy.bound("app.raygent", "app.raygent", signer, signer)
                || !NoticePolicy.bound("org.reader", "org.reader", signer, signer)
                || NoticePolicy.bound("org.reader", "org.other", signer, signer)
                || NoticePolicy.bound("org.reader", "org.reader", signer, "wrong")
                || NoticePolicy.bound("app.sol", "app.sol", signer, signer)) throw new AssertionError();
        System.out.println("NoticePolicy OK");
    }
}
