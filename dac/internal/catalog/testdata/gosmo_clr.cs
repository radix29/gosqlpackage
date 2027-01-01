using System; using System.Collections; using System.Data.SqlTypes; using Microsoft.SqlServer.Server;
[Serializable][SqlUserDefinedType(Format.Native)] public struct T : INullable { int x; public bool IsNull { get { return false; } } public static T Null { get { return new T(); } } public static T Parse(SqlString s) { return new T(); } public override string ToString() { return "T"; } }
[Serializable][SqlUserDefinedAggregate(Format.Native)] public struct A { int x; public void Init() { } public void Accumulate(int v) { } public void Merge(A a) { } public int Terminate() { return 0; } }
public class C { [SqlFunction] public static int F() { return 0; } [SqlProcedure] public static void P() { } public static void R() { }
[SqlFunction(FillRowMethodName = "Fill")] public static IEnumerable G() { return new int[0]; } public static void Fill(object o, out int i) { i = 0; } }
